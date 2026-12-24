package subsonic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"mini-subsonic/internal/db"
)

const (
	onlineLyricsUserAgent                 = "mini-subsonic/" + ServerVersion + " (https://github.com/chillicez/mini-subsonic)"
	onlineLyricsTotalTimeout              = 8 * time.Second
	onlineLyricsRequestTimeout            = 5 * time.Second
	lyricaTotalTimeout                    = 20 * time.Second
	lyricaRequestTimeout                  = 12 * time.Second
	onlineLyricsMissTTL                   = 7 * 24 * time.Hour  // 7 days for non-instrumental tracks
	onlineLyricsPlainRefreshTTL           = 7 * 24 * time.Hour  // 7 days before re-checking cached plain lyrics for synced upgrade
	onlineLyricsSyncedRefreshTTL          = 90 * 24 * time.Hour // 90 days before re-checking cached synced lyrics for a better version
	onlineLyricsPlainUpgradeMinSimilarity = 0.70                // minimum bigram Dice similarity to replace cached lyrics
	lrclibSyncedDurTolerance              = 5.0                 // seconds: strict for synced LRC timestamps
	lrclibPlainDurTolerance               = 60.0                // seconds: relaxed for unsynced plain lyrics
)

var (
	errLyricsNotFound = errors.New("lyrics not found")

	// Trailing bracketed/dashed/tilded suffix patterns: (...), （...）, [...], 【...】, - ... -, ~ ... ~, - ...
	trailingSuffixPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\s*\(([^()]+)\)\s*$`),
		regexp.MustCompile(`\s*（([^（）]+)）\s*$`),
		regexp.MustCompile(`\s*\[([^\[\]]+)\]\s*$`),
		regexp.MustCompile(`\s*【([^【】]+)】\s*$`),
		regexp.MustCompile(`\s*-\s*([^-]+?)\s*-\s*$`),
		regexp.MustCompile(`\s*~\s*([^~]+?)\s*~\s*$`),
		regexp.MustCompile(`\s+-\s+([^-]+)$`),
	}

	// Strict whitelist of version/edition keywords that may be stripped from a trailing suffix.
	versionKeywordRe = regexp.MustCompile(`(?i)\b(mix|remix|rework|edit|ver\.?|version|live|acoustic|remaster(?:ed)?|album|single|radio|extended|short|full|original|tv[\s-]*size|game[\s-]*size|piano|ballad|unplugged|re-?arrange|arrange|demo)\b`)

	// Trailing feat./ft./featuring patterns (bracketed or bare) for artist and title fallback.
	trailingFeatPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\s*\(\s*(?:feat\.?|ft\.?|featuring)\s+[^()]+\)\s*$`),
		regexp.MustCompile(`(?i)\s*（\s*(?:feat\.?|ft\.?|featuring)\s+[^（）]+）\s*$`),
		regexp.MustCompile(`(?i)\s*\[\s*(?:feat\.?|ft\.?|featuring)\s+[^\[\]]+\]\s*$`),
		regexp.MustCompile(`(?i)\s*【\s*(?:feat\.?|ft\.?|featuring)\s+[^【】]+】\s*$`),
		regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring)\s+.+$`),
	}

	// Instrumental / off-vocal markers: skip online lookup so vocal lyrics are not attached to instrumentals.
	instrumentalTitleRe = regexp.MustCompile(`(?i)(\b(instrumental|off[\s-]*vocal|karaoke|inst\.?)\b|カラオケ|オフボーカル|伴奏|纯音乐|純音樂)`)
)

// LyricsProvider fetches lyrics from an external online source.
// definitiveMiss==true indicates the provider confirmed no lyrics exist (eligible for negative caching).
type LyricsProvider interface {
	Name() string
	TotalTimeout() time.Duration
	Fetch(ctx context.Context, song *db.SongRecord) (lyrics string, definitiveMiss bool, err error)
}

func newLyricsProvider(name, lrclibBaseURL, lyricaBaseURL string) LyricsProvider {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "lrclib":
		base := strings.TrimRight(strings.TrimSpace(lrclibBaseURL), "/")
		if base == "" {
			base = "https://lrclib.net"
		}
		return &lrclibProvider{
			baseURL: base,
			client:  &http.Client{Timeout: onlineLyricsRequestTimeout},
		}
	case "lyrica":
		base := strings.TrimRight(strings.TrimSpace(lyricaBaseURL), "/")
		u, err := url.Parse(base)
		if base == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			slog.Warn("lyrica provider selected without valid lyrica_base_url; online lyrics lookup disabled",
				"lyrica_base_url", lyricaBaseURL)
			return nil
		}
		return &lyricaProvider{
			baseURL: base,
			client:  &http.Client{Timeout: lyricaRequestTimeout},
		}
	default:
		slog.Warn("unknown online lyrics provider configured, disabling online lookup", "provider", name)
		return nil
	}
}

type lrclibProvider struct {
	baseURL string
	client  *http.Client
}

type lrclibTrack struct {
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
}

func (p *lrclibProvider) Name() string                { return "lrclib" }
func (p *lrclibProvider) TotalTimeout() time.Duration { return onlineLyricsTotalTimeout }

func (p *lrclibProvider) Fetch(ctx context.Context, song *db.SongRecord) (string, bool, error) {
	if song == nil {
		return "", true, nil
	}
	rawTitle := strings.TrimSpace(song.Title)
	artist := strings.TrimSpace(song.Artist)
	if rawTitle == "" || artist == "" {
		return "", true, nil
	}
	if isInstrumentalTitle(rawTitle) {
		return "", true, nil
	}

	// Stage 1: Exact full-title lookup via /api/get.
	tr, err := p.getExact(ctx, rawTitle, artist, strings.TrimSpace(song.Album), song.DurationSec)
	if err == nil && tr != nil {
		if lyr := pickLRCLIBLyrics(tr, true); lyr != "" {
			return lyr, false, nil
		}
		// Provider explicitly marked track instrumental or empty.
		if tr.Instrumental {
			return "", true, nil
		}
	} else if err != nil && !errors.Is(err, errLyricsNotFound) {
		return "", false, err
	}

	// Stage 2: Only if full title+artist missed AND stripping version/feat. suffixes simplifies title or artist.
	cleanTitle := stripTitleFallback(rawTitle)
	cleanArtist := stripFeatSuffix(artist)
	if (cleanTitle == rawTitle && cleanArtist == artist) || len([]rune(cleanTitle)) < 2 || len([]rune(cleanArtist)) < 1 {
		return "", true, nil
	}

	// Stage 2a: Exact /api/get with cleaned title & artist.
	tr2, err2 := p.getExact(ctx, cleanTitle, cleanArtist, strings.TrimSpace(song.Album), song.DurationSec)
	if err2 == nil && tr2 != nil {
		if lyr := pickLRCLIBLyrics(tr2, true); lyr != "" {
			return lyr, false, nil
		}
	} else if err2 != nil && !errors.Is(err2, errLyricsNotFound) {
		return "", false, err2
	}

	// Stage 2b: /api/search with strict NFKC title+artist match and closest-duration ranking.
	cands, err3 := p.search(ctx, cleanTitle, cleanArtist)
	if err3 != nil {
		return "", false, err3
	}
	if lyr := selectBestLRCLIBCandidate(cands, rawTitle, cleanTitle, artist, cleanArtist, song.DurationSec); lyr != "" {
		return lyr, false, nil
	}
	return "", true, nil
}

func (p *lrclibProvider) getExact(ctx context.Context, title, artist, album string, durSec float64) (*lrclibTrack, error) {
	q := url.Values{}
	q.Set("track_name", title)
	q.Set("artist_name", artist)
	if album != "" {
		q.Set("album_name", album)
	}
	if durSec > 0 {
		q.Set("duration", strconv.Itoa(int(math.Round(durSec))))
	}
	endpoint := p.baseURL + "/api/get?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", onlineLyricsUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errLyricsNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("lrclib /api/get status %d", resp.StatusCode)
	}
	var tr lrclibTrack
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, err
	}
	return &tr, nil
}

func (p *lrclibProvider) search(ctx context.Context, title, artist string) ([]lrclibTrack, error) {
	q := url.Values{}
	q.Set("track_name", title)
	q.Set("artist_name", artist)
	endpoint := p.baseURL + "/api/search?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", onlineLyricsUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("lrclib /api/search status %d", resp.StatusCode)
	}
	var list []lrclibTrack
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

func pickLRCLIBLyrics(tr *lrclibTrack, allowSynced bool) string {
	if tr == nil || tr.Instrumental {
		return ""
	}
	if allowSynced {
		if s := strings.TrimSpace(tr.SyncedLyrics); s != "" {
			return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		}
	}
	if s := strings.TrimSpace(tr.PlainLyrics); s != "" {
		return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	}
	return ""
}

// selectBestLRCLIBCandidate enforces strict NFKC title & artist matching (including feat.-stripped base),
// preferring the closest-duration synced lyrics (<=5s) and falling back to closest-duration plain lyrics.
func selectBestLRCLIBCandidate(cands []lrclibTrack, rawTitle, cleanTitle, rawArtist, cleanArtist string, songDur float64) string {
	wantRawTitle := db.NormalizeMeta(rawTitle)
	wantCleanTitle := db.NormalizeMeta(cleanTitle)
	wantRawArtist := db.NormalizeMeta(rawArtist)
	wantCleanArtist := db.NormalizeMeta(cleanArtist)

	bestSynced := ""
	bestSyncedDiff := math.MaxFloat64
	bestPlain := ""
	bestPlainDiff := math.MaxFloat64

	for i := range cands {
		c := &cands[i]
		if c.Instrumental {
			continue
		}
		cTitle := db.NormalizeMeta(c.TrackName)
		cTitleBase := db.NormalizeMeta(stripTitleFallback(c.TrackName))
		if cTitle != wantRawTitle && cTitle != wantCleanTitle && cTitleBase != wantCleanTitle {
			continue
		}
		cArtist := db.NormalizeMeta(c.ArtistName)
		cArtistBase := db.NormalizeMeta(stripFeatSuffix(c.ArtistName))
		if cArtist != wantRawArtist && cArtist != wantCleanArtist && cArtistBase != wantCleanArtist {
			continue
		}

		diff := 0.0
		if songDur > 0 && c.Duration > 0 {
			diff = math.Abs(c.Duration - songDur)
		}
		if s := strings.TrimSpace(c.SyncedLyrics); s != "" && diff <= lrclibSyncedDurTolerance {
			if diff < bestSyncedDiff {
				bestSyncedDiff = diff
				bestSynced = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
			}
		}
		if p := strings.TrimSpace(c.PlainLyrics); p != "" && diff <= lrclibPlainDurTolerance {
			if diff < bestPlainDiff {
				bestPlainDiff = diff
				bestPlain = strings.ReplaceAll(strings.ReplaceAll(p, "\r\n", "\n"), "\r", "\n")
			}
		}
	}
	if bestSynced != "" {
		return bestSynced
	}
	return bestPlain
}

func stripFeatSuffix(s string) string {
	cur := strings.TrimSpace(s)
	for {
		changed := false
		for _, re := range trailingFeatPatterns {
			m := re.FindStringIndex(cur)
			if len(m) == 2 {
				candidate := strings.TrimSpace(cur[:m[0]])
				if len([]rune(candidate)) >= 2 {
					cur = candidate
					changed = true
					break
				}
			}
		}
		if !changed {
			break
		}
	}
	return cur
}

func stripTitleFallback(title string) string {
	cur := strings.TrimSpace(title)
	for {
		next := stripVersionSuffix(stripFeatSuffix(cur))
		if next == cur {
			break
		}
		cur = next
	}
	return cur
}

func isInstrumentalTitle(title string) bool {
	return instrumentalTitleRe.MatchString(title)
}

// stripVersionSuffix removes trailing version/edition descriptors (e.g. "(live edit)", "-Album Mix-")
// ONLY when the trailing segment contains a whitelisted version keyword.
func stripVersionSuffix(title string) string {
	cur := strings.TrimSpace(title)
	for {
		changed := false
		for _, re := range trailingSuffixPatterns {
			m := re.FindStringSubmatchIndex(cur)
			if len(m) >= 4 {
				inner := strings.TrimSpace(cur[m[2]:m[3]])
				if versionKeywordRe.MatchString(inner) {
					candidate := strings.TrimSpace(cur[:m[0]])
					if len([]rune(candidate)) >= 2 {
						cur = candidate
						changed = true
						break
					}
				}
			}
		}
		if !changed {
			break
		}
	}
	return cur
}

// --- Fingerprint-based Lyrics Cache ---

func songLyricsCacheKey(song *db.SongRecord) string {
	if song == nil {
		return ""
	}
	if fp := strings.TrimSpace(song.ContentFP); fp != "" {
		return fp
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d", song.SourcePath, song.CueIndex)))
	return hex.EncodeToString(sum[:16])
}

func (s *Server) lyricsCachePaths(song *db.SongRecord) (lrcPath, missPath, key string) {
	dir := strings.TrimSpace(s.currentCfg().LyricsCacheDir)
	if dir == "" || song == nil {
		return "", "", ""
	}
	key = songLyricsCacheKey(song)
	if key == "" {
		return "", "", ""
	}
	return filepath.Join(dir, key+".lrc"), filepath.Join(dir, key+".miss"), key
}

// readCachedLyricsMeta reads previously cached online lyrics and its file ModTime from disk (no network I/O).
func (s *Server) readCachedLyricsMeta(song *db.SongRecord) (string, time.Time, bool) {
	lrcPath, _, _ := s.lyricsCachePaths(song)
	if lrcPath == "" {
		return "", time.Time{}, false
	}
	st, err := os.Stat(lrcPath)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return "", time.Time{}, false
	}
	data, err := os.ReadFile(lrcPath)
	if err != nil || len(data) == 0 {
		return "", time.Time{}, false
	}
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n"))
	if text == "" {
		return "", time.Time{}, false
	}
	return text, st.ModTime(), true
}

// readCachedLyrics reads previously cached online lyrics for song from disk (no network I/O).
func (s *Server) readCachedLyrics(song *db.SongRecord) string {
	text, _, ok := s.readCachedLyricsMeta(song)
	if !ok {
		return ""
	}
	return text
}

func isSyncedLRC(text string) bool {
	return lrcTimeRe.MatchString(text)
}

// shouldRefreshCachedLyrics reports whether a cached lyrics file has exceeded its refresh TTL
// (7 days for plain text, 90 days for synced LRC) while online lyrics lookup is enabled.
func (s *Server) shouldRefreshCachedLyrics(text string, modTime time.Time) bool {
	rt := s.runtime()
	if !rt.cfg.OnlineLyricsEnabled || rt.lyricsProvider == nil || text == "" {
		return false
	}
	if isSyncedLRC(text) {
		return time.Since(modTime) >= onlineLyricsSyncedRefreshTTL
	}
	return time.Since(modTime) >= onlineLyricsPlainRefreshTTL
}

// syncedLRCQualityScore evaluates structural quality of a synced LRC against songDur:
// timestamp validity vs duration, song coverage completeness, unique timed lines, and sub-second precision.
func syncedLRCQualityScore(lrc string, songDur float64) (score float64, overshoots bool) {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(lrc, "\r\n", "\n"), "\r", "\n"), "\n")
	uniqTS := make(map[int64]bool)
	nonZeroFrac := 0
	totalTS := 0
	var maxSec float64

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || lrcMetaRe.MatchString(line) {
			continue
		}
		matches := lrcTimeRe.FindAllStringSubmatch(line, -1)
		if len(matches) == 0 {
			continue
		}
		textOnly := strings.TrimSpace(lrcTimeRe.ReplaceAllString(line, ""))
		if textOnly == "" {
			continue
		}
		for _, m := range matches {
			mm, _ := strconv.Atoi(m[1])
			ss, _ := strconv.Atoi(m[2])
			ms := 0
			if len(m) >= 4 && m[3] != "" {
				frac := m[3]
				switch len(frac) {
				case 1:
					ms, _ = strconv.Atoi(frac)
					ms *= 100
				case 2:
					ms, _ = strconv.Atoi(frac)
					ms *= 10
				default:
					ms, _ = strconv.Atoi(frac[:3])
				}
			}
			totalMS := int64(mm*60+ss)*1000 + int64(ms)
			uniqTS[totalMS] = true
			totalTS++
			if ms > 0 {
				nonZeroFrac++
			}
			sec := float64(totalMS) / 1000.0
			if sec > maxSec {
				maxSec = sec
			}
		}
	}

	if totalTS == 0 {
		return 0, false
	}
	if songDur > 0 && maxSec > songDur+10 {
		overshoots = true
	}

	// 1. Duration validity (0 or +30)
	if !overshoots {
		score += 30
	}
	// 2. Song coverage completeness (0 ~ +30)
	if songDur > 30 {
		cov := maxSec / songDur
		if cov > 1.0 {
			cov = 1.0
		}
		score += cov * 30.0
	}
	// 3. Unique timed line density (0 ~ +36)
	uCount := len(uniqTS)
	if uCount > 120 {
		uCount = 120
	}
	score += float64(uCount) * 0.3
	// 4. Sub-second timestamp precision (+10 if >50% of timestamps have non-zero ms)
	if nonZeroFrac*2 > totalTS {
		score += 10
	}
	return score, overshoots
}

// isBetterSyncedLyrics compares a newly fetched synced LRC against an existing cached synced LRC.
// Returns true only when both match the same song (similarity >= 0.70), the new LRC does not
// overshoot song duration (unless old also did), and newScore exceeds oldScore by >= 5.0 points.
func isBetterSyncedLyrics(oldLRC, newLRC string, songDur float64) (better bool, sim, oldScore, newScore float64) {
	if strings.TrimSpace(oldLRC) == strings.TrimSpace(newLRC) {
		return false, 1.0, 0, 0
	}
	sim = lyricsTextSimilarity(oldLRC, newLRC)
	if sim < onlineLyricsPlainUpgradeMinSimilarity {
		return false, sim, 0, 0
	}
	var oldOver, newOver bool
	oldScore, oldOver = syncedLRCQualityScore(oldLRC, songDur)
	newScore, newOver = syncedLRCQualityScore(newLRC, songDur)
	if newOver && !oldOver {
		return false, sim, oldScore, newScore
	}
	return newScore >= oldScore+5.0, sim, oldScore, newScore
}

func stripLRCToPlain(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	var sb strings.Builder
	for _, rawLine := range strings.Split(s, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || lrcMetaRe.MatchString(line) {
			continue
		}
		cleaned := strings.TrimSpace(lrcTimeRe.ReplaceAllString(line, ""))
		if cleaned != "" {
			sb.WriteString(cleaned)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func normalizeLyricsRunes(s string) []rune {
	norm := db.NormalizeMeta(stripLRCToPlain(s))
	out := make([]rune, 0, len(norm))
	for _, r := range norm {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			out = append(out, r)
		}
	}
	return out
}

// lyricsTextSimilarity computes the character bigram Sørensen–Dice similarity (0.0~1.0)
// between two lyrics texts after stripping LRC timestamps/metadata, whitespace, and punctuation.
func lyricsTextSimilarity(a, b string) float64 {
	ra := normalizeLyricsRunes(a)
	rb := normalizeLyricsRunes(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	if len(ra) < 10 || len(rb) < 10 {
		if string(ra) == string(rb) {
			return 1.0
		}
		return 0.0
	}
	bgA := make(map[[2]rune]int, len(ra)-1)
	for i := 0; i < len(ra)-1; i++ {
		bgA[[2]rune{ra[i], ra[i+1]}]++
	}
	inter := 0
	for i := 0; i < len(rb)-1; i++ {
		bg := [2]rune{rb[i], rb[i+1]}
		if bgA[bg] > 0 {
			bgA[bg]--
			inter++
		}
	}
	return float64(2*inter) / float64((len(ra)-1)+(len(rb)-1))
}

func (s *Server) isLyricsNegCached(missPath string, song *db.SongRecord) bool {
	if missPath == "" {
		return false
	}
	st, err := os.Stat(missPath)
	if err != nil {
		return false
	}
	// Instrumental / off-vocal / karaoke tracks: .miss never expires.
	if song != nil && isInstrumentalTitle(song.Title) {
		return true
	}
	return time.Since(st.ModTime()) < onlineLyricsMissTTL
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// fetchOnlineLyrics fetches lyrics via configured provider with singleflight deduplication,
// fingerprint disk caching, negative (.miss) caching, 7-day plain-to-synced / 90-day synced refresh checks, and bounded timeout.
func (s *Server) fetchOnlineLyrics(ctx context.Context, song *db.SongRecord) string {
	rt := s.runtime()
	if !rt.cfg.OnlineLyricsEnabled || rt.lyricsProvider == nil || song == nil {
		return ""
	}
	lrcPath, missPath, key := s.lyricsCachePaths(song)
	if key == "" {
		return ""
	}
	if cached, modTime, ok := s.readCachedLyricsMeta(song); ok && !s.shouldRefreshCachedLyrics(cached, modTime) {
		return cached
	}
	if _, _, hasCached := s.readCachedLyricsMeta(song); !hasCached && s.isLyricsNegCached(missPath, song) {
		return ""
	}

	val := s.lyricsFlight.Do(key, func() string {
		existingCached := ""
		if cached, modTime, ok := s.readCachedLyricsMeta(song); ok {
			if !s.shouldRefreshCachedLyrics(cached, modTime) {
				return cached
			}
			existingCached = cached
		}
		if existingCached == "" && s.isLyricsNegCached(missPath, song) {
			return ""
		}

		provider := rt.lyricsProvider
		timeout := provider.TotalTimeout()
		if timeout <= 0 {
			timeout = onlineLyricsTotalTimeout
		}
		// Detach from the first caller's cancel signal so skipping a track doesn't abort
		// concurrent waiters or prevent caching the fetched lyrics.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()

		lyrics, defMiss, err := provider.Fetch(fetchCtx, song)
		if err != nil {
			slog.Warn("online lyrics fetch failed",
				"provider", provider.Name(),
				"song_id", song.ID,
				"title", song.Title,
				"artist", song.Artist,
				"err", err,
			)
			return existingCached
		}

		// Refresh path for existing cached lyrics (7-day plain upgrade or 90-day synced quality check).
		if existingCached != "" {
			now := time.Now()
			if isSyncedLRC(existingCached) {
				if lyrics != "" && isSyncedLRC(lyrics) {
					better, sim, oldScore, newScore := isBetterSyncedLyrics(existingCached, lyrics, song.DurationSec)
					if better {
						if lrcPath != "" {
							if wErr := writeFileAtomic(lrcPath, []byte(lyrics)); wErr != nil {
								slog.Warn("lyrics cache synced upgrade write failed", "path", lrcPath, "err", wErr)
							}
						}
						slog.Info("online synced lyrics cache upgraded",
							"provider", provider.Name(),
							"song_id", song.ID,
							"title", song.Title,
							"artist", song.Artist,
							"cache_key", key,
							"similarity", fmt.Sprintf("%.3f", sim),
							"old_score", fmt.Sprintf("%.1f", oldScore),
							"new_score", fmt.Sprintf("%.1f", newScore),
						)
						return lyrics
					}
					if lrcPath != "" {
						_ = os.Chtimes(lrcPath, now, now)
					}
					slog.Info("online synced lyrics refresh kept existing cache",
						"provider", provider.Name(),
						"song_id", song.ID,
						"title", song.Title,
						"artist", song.Artist,
						"cache_key", key,
						"similarity", fmt.Sprintf("%.3f", sim),
						"old_score", fmt.Sprintf("%.1f", oldScore),
						"new_score", fmt.Sprintf("%.1f", newScore),
					)
					return existingCached
				}
				if lrcPath != "" {
					_ = os.Chtimes(lrcPath, now, now)
				}
				slog.Info("online synced lyrics refresh found no synced replacement; keeping existing cache",
					"provider", provider.Name(),
					"song_id", song.ID,
					"title", song.Title,
					"artist", song.Artist,
					"cache_key", key,
				)
				return existingCached
			}

			// Plain-to-synced upgrade path: only replace cached plain lyrics when the new result
			// is synced LRC AND has high text similarity with the cached plain lyrics.
			if lyrics != "" && isSyncedLRC(lyrics) {
				sim := lyricsTextSimilarity(existingCached, lyrics)
				if sim >= onlineLyricsPlainUpgradeMinSimilarity {
					if lrcPath != "" {
						if wErr := writeFileAtomic(lrcPath, []byte(lyrics)); wErr != nil {
							slog.Warn("lyrics cache upgrade write failed", "path", lrcPath, "err", wErr)
						}
					}
					slog.Info("online lyrics upgraded from plain to synced",
						"provider", provider.Name(),
						"song_id", song.ID,
						"title", song.Title,
						"artist", song.Artist,
						"cache_key", key,
						"similarity", fmt.Sprintf("%.3f", sim),
					)
					return lyrics
				}
				// Low similarity: keep existing plain lyrics and bump mtime for another 7 days.
				if lrcPath != "" {
					_ = os.Chtimes(lrcPath, now, now)
				}
				slog.Info("online synced lyrics skipped due to low similarity with cached plain lyrics",
					"provider", provider.Name(),
					"song_id", song.ID,
					"title", song.Title,
					"artist", song.Artist,
					"cache_key", key,
					"similarity", fmt.Sprintf("%.3f", sim),
				)
				return existingCached
			}
			// Still plain or not found: keep existing plain lyrics and bump mtime for another 7 days.
			if lrcPath != "" {
				_ = os.Chtimes(lrcPath, now, now)
			}
			slog.Info("online lyrics plain refresh found no synced upgrade; keeping cached plain lyrics",
				"provider", provider.Name(),
				"song_id", song.ID,
				"title", song.Title,
				"artist", song.Artist,
				"cache_key", key,
			)
			return existingCached
		}

		if lyrics != "" {
			if lrcPath != "" {
				if wErr := writeFileAtomic(lrcPath, []byte(lyrics)); wErr != nil {
					slog.Warn("lyrics cache write failed", "path", lrcPath, "err", wErr)
				} else if missPath != "" {
					_ = os.Remove(missPath)
				}
			}
			slog.Info("online lyrics fetched and cached",
				"provider", provider.Name(),
				"song_id", song.ID,
				"title", song.Title,
				"artist", song.Artist,
				"cache_key", key,
			)
			return lyrics
		}
		if defMiss && missPath != "" {
			_ = writeFileAtomic(missPath, []byte("miss\n"))
			slog.Info("online lyrics not found (neg-cached)",
				"provider", provider.Name(),
				"song_id", song.ID,
				"title", song.Title,
				"artist", song.Artist,
				"cache_key", key,
			)
		}
		return ""
	})
	return val
}

type lyricsFlightCall struct {
	wg  sync.WaitGroup
	val string
}

type lyricsFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*lyricsFlightCall
}

func (g *lyricsFlightGroup) Do(key string, fn func() string) string {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*lyricsFlightCall)
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val
	}
	c := &lyricsFlightCall{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		c.wg.Done()
	}()
	c.val = fn()
	return c.val
}

// --- Lyrica Aggregator Provider ---

type lyricaProvider struct {
	baseURL string
	client  *http.Client
}

type lyricaTimedLine struct {
	Text      string  `json:"text"`
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
}

type lyricaResponse struct {
	Status string `json:"status"`
	Data   *struct {
		Source        string            `json:"source"`
		Artist        string            `json:"artist"`
		Title         string            `json:"title"`
		Duration      float64           `json:"duration"`
		Instrumental  bool              `json:"instrumental"`
		HasTimestamps bool              `json:"hasTimestamps"`
		Lyrics        string            `json:"lyrics"`
		TimedLyrics   []lyricaTimedLine `json:"timed_lyrics"`
	} `json:"data"`
}

func (p *lyricaProvider) Name() string                { return "lyrica" }
func (p *lyricaProvider) TotalTimeout() time.Duration { return lyricaTotalTimeout }

func (p *lyricaProvider) Fetch(ctx context.Context, song *db.SongRecord) (string, bool, error) {
	if song == nil {
		return "", true, nil
	}
	rawTitle := strings.TrimSpace(song.Title)
	rawArtist := strings.TrimSpace(song.Artist)
	if rawTitle == "" || rawArtist == "" {
		return "", true, nil
	}
	if isInstrumentalTitle(rawTitle) {
		return "", true, nil
	}

	// Stage 1: Full title + artist.
	lyr, err := p.query(ctx, rawArtist, rawTitle)
	if err == nil && lyr != "" {
		return lyr, false, nil
	}
	if err != nil && !errors.Is(err, errLyricsNotFound) {
		return "", false, err
	}

	// Stage 2: Version/feat.-stripped fallback if either title or artist changed.
	cleanTitle := stripTitleFallback(rawTitle)
	cleanArtist := stripFeatSuffix(rawArtist)
	if (cleanTitle == rawTitle && cleanArtist == rawArtist) || len([]rune(cleanTitle)) < 2 || len([]rune(cleanArtist)) < 1 {
		return "", true, nil
	}

	lyr2, err2 := p.query(ctx, cleanArtist, cleanTitle)
	if err2 == nil && lyr2 != "" {
		return lyr2, false, nil
	}
	if err2 != nil && !errors.Is(err2, errLyricsNotFound) {
		return "", false, err2
	}
	return "", true, nil
}

func (p *lyricaProvider) query(ctx context.Context, artist, title string) (string, error) {
	q := url.Values{}
	q.Set("artist", artist)
	q.Set("song", title)
	q.Set("timestamps", "true")
	q.Set("fast", "true")
	endpoint := p.baseURL + "/lyrics/?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", onlineLyricsUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return "", errLyricsNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("lyrica /lyrics/ status %d", resp.StatusCode)
	}

	var lr lyricaResponse
	if err := json.NewDecoder(resp.Body).Decode(&lr); err != nil {
		return "", err
	}
	if lr.Status != "success" || lr.Data == nil || lr.Data.Instrumental {
		return "", errLyricsNotFound
	}

	// Prefer timed_lyrics array when present so sources like netease (whose data.lyrics omits [mm:ss.xx])
	// still produce standard synced LRC.
	if len(lr.Data.TimedLyrics) > 0 {
		var sb strings.Builder
		for _, line := range lr.Data.TimedLyrics {
			ms := int64(math.Round(line.StartTime))
			if ms < 0 {
				ms = 0
			}
			mm := ms / 60000
			ss := (ms % 60000) / 1000
			cs := (ms % 1000) / 10
			fmt.Fprintf(&sb, "[%02d:%02d.%02d]%s\n", mm, ss, cs, strings.TrimSpace(line.Text))
		}
		if out := strings.TrimSpace(sb.String()); out != "" {
			return out, nil
		}
	}

	plain := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(lr.Data.Lyrics, "\r\n", "\n"), "\r", "\n"))
	if plain == "" {
		return "", errLyricsNotFound
	}
	return plain, nil
}
