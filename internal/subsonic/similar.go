package subsonic

import (
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"mini-subsonic/internal/db"
)

type similarSeed struct {
	isArtistRadio  bool
	song           *db.SongRecord
	artistID       int64
	albumID        int64
	baseTitle      string
	baseArtist     string
	albumArtist    string
	primaryGenre   string
	genreTokens    map[string]bool
	year           int
	durationSec    float64
	isInstrumental bool
	dirLevel1      string
	dirLevel2      string
}

type scoredCandidate struct {
	song        db.SongRecord
	score       float64
	jitterScore float64
}

func (s *Server) handleGetSimilarSongs(w http.ResponseWriter, r *http.Request) {
	s.handleSimilarSongsCommon(w, r, false)
}

func (s *Server) handleGetSimilarSongs2(w http.ResponseWriter, r *http.Request) {
	s.handleSimilarSongsCommon(w, r, true)
}

func (s *Server) handleSimilarSongsCommon(w http.ResponseWriter, r *http.Request, preferArtist bool) {
	rawID := strings.TrimSpace(r.FormValue("id"))
	id, ok := parseIDParam(rawID)
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	count := parseIntDefault(r.FormValue("count"), 50)
	if count <= 0 {
		count = 50
	}
	if count > 500 {
		count = 500
	}

	user := strings.TrimSpace(r.FormValue("u"))
	seed, err := s.resolveSimilarSeed(rawID, id, preferArtist)
	if err != nil {
		slog.Error("getSimilarSongs resolve seed failed", "id", rawID, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	var children []Child
	if seed != nil {
		songs, prefs, err := s.recommendSimilarSongs(user, seed, count)
		if err != nil {
			slog.Error("getSimilarSongs recommend failed", "id", rawID, "err", err)
			s.writeResponse(w, r, errResponse(0, err.Error()))
			return
		}
		children = s.similarSongsToChildren(r, songs, prefs)
	}

	resp := okResponse()
	if preferArtist {
		resp.SimilarSongs2 = &SongsList{Song: children}
	} else {
		resp.SimilarSongs = &SongsList{Song: children}
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) resolveSimilarSeed(rawID string, id int64, preferArtist bool) (*similarSeed, error) {
	// Explicit prefixes win unconditionally.
	switch {
	case strings.HasPrefix(rawID, "ar-"):
		return s.buildArtistSeed(id)
	case strings.HasPrefix(rawID, "al-"):
		return s.buildAlbumSeed(id)
	case strings.HasPrefix(rawID, "tr-"), strings.HasPrefix(rawID, "sg-"):
		return s.buildSongSeed(id)
	}

	if preferArtist {
		// getSimilarSongs2 (ID3): Artist -> Song -> Album
		if seed, err := s.buildArtistSeed(id); err != nil || seed != nil {
			return seed, err
		}
		if seed, err := s.buildSongSeed(id); err != nil || seed != nil {
			return seed, err
		}
		return s.buildAlbumSeed(id)
	}

	// getSimilarSongs: Song -> Album -> Artist
	if seed, err := s.buildSongSeed(id); err != nil || seed != nil {
		return seed, err
	}
	if seed, err := s.buildAlbumSeed(id); err != nil || seed != nil {
		return seed, err
	}
	return s.buildArtistSeed(id)
}

func (s *Server) buildSongSeed(songID int64) (*similarSeed, error) {
	sg, err := s.store.GetSongByID(songID)
	if err != nil || sg == nil {
		return nil, err
	}
	var dirPath string
	if alb, aErr := s.store.GetAlbumByID(sg.AlbumID); aErr == nil && alb != nil {
		dirPath = alb.DirPath
	}
	l1, l2 := extractMediaDirLevels(s.currentCfg().MediaRoot, dirPath)
	return &similarSeed{
		isArtistRadio:  false,
		song:           sg,
		artistID:       sg.ArtistID,
		albumID:        sg.AlbumID,
		baseTitle:      db.NormalizeMeta(stripTitleFallback(sg.Title)),
		baseArtist:     db.NormalizeMeta(stripFeatSuffix(sg.Artist)),
		albumArtist:    strings.TrimSpace(sg.AlbumArtist),
		primaryGenre:   strings.TrimSpace(sg.Genre),
		genreTokens:    splitGenreTokens(sg.Genre),
		year:           sg.Year,
		durationSec:    sg.DurationSec,
		isInstrumental: isInstrumentalTitle(sg.Title),
		dirLevel1:      l1,
		dirLevel2:      l2,
	}, nil
}

func (s *Server) buildAlbumSeed(albumID int64) (*similarSeed, error) {
	alb, err := s.store.GetAlbumByID(albumID)
	if err != nil || alb == nil {
		return nil, err
	}
	songs, _ := s.store.ListSongsByAlbum(alb.ID)
	var avgDur float64
	vocalCount := 0
	for _, sg := range songs {
		avgDur += sg.DurationSec
		if !isInstrumentalTitle(sg.Title) {
			vocalCount++
		}
	}
	if len(songs) > 0 {
		avgDur /= float64(len(songs))
	}
	l1, l2 := extractMediaDirLevels(s.currentCfg().MediaRoot, alb.DirPath)
	return &similarSeed{
		isArtistRadio:  false,
		artistID:       alb.ArtistID,
		albumID:        alb.ID,
		baseArtist:     db.NormalizeMeta(stripFeatSuffix(alb.ArtistName)),
		albumArtist:    strings.TrimSpace(alb.ArtistName),
		primaryGenre:   strings.TrimSpace(alb.Genre),
		genreTokens:    splitGenreTokens(alb.Genre),
		year:           alb.Year,
		durationSec:    avgDur,
		isInstrumental: len(songs) > 0 && vocalCount == 0,
		dirLevel1:      l1,
		dirLevel2:      l2,
	}, nil
}

func (s *Server) buildArtistSeed(artistID int64) (*similarSeed, error) {
	ar, err := s.store.GetArtistByID(artistID)
	if err != nil || ar == nil {
		return nil, err
	}
	// Sample both albums owned by this artist AND songs credited to this artist
	// (critical for compilation / doujin-circle artists whose albums belong to Various Artists or a circle).
	albums, _ := s.store.ListAlbumsByArtist(ar.ID)
	songs, _ := s.store.ListSongsByArtistPivot(ar.ID, "", 0, 50)

	albumIDSet := make(map[int64]bool, len(albums)+len(songs))
	albumIDs := make([]int64, 0, len(albums)+len(songs))
	for _, alb := range albums {
		if !albumIDSet[alb.ID] {
			albumIDSet[alb.ID] = true
			albumIDs = append(albumIDs, alb.ID)
		}
	}
	for _, sg := range songs {
		if !albumIDSet[sg.AlbumID] {
			albumIDSet[sg.AlbumID] = true
			albumIDs = append(albumIDs, sg.AlbumID)
		}
	}
	albumDirMap, _ := s.store.LookupAlbumDirPaths(albumIDs)

	genreFreq := make(map[string]int)
	l1Freq := make(map[string]int)
	l2Freq := make(map[string]int)
	aaFreq := make(map[string]int)
	var years []int
	var durSum float64
	durCount := 0
	vocalCount := 0

	for _, sg := range songs {
		if g := strings.TrimSpace(sg.Genre); g != "" {
			genreFreq[g]++
		}
		if sg.Year > 0 {
			years = append(years, sg.Year)
		}
		if sg.DurationSec > 0 {
			durSum += sg.DurationSec
			durCount++
		}
		if !isInstrumentalTitle(sg.Title) {
			vocalCount++
		}
		if aa := strings.TrimSpace(sg.AlbumArtist); aa != "" && !strings.EqualFold(aa, "Various Artists") {
			aaFreq[aa]++
		}
		if dir := albumDirMap[sg.AlbumID]; dir != "" {
			l1, l2 := extractMediaDirLevels(s.currentCfg().MediaRoot, dir)
			if l1 != "" {
				l1Freq[l1]++
			}
			if l2 != "" {
				l2Freq[l2]++
			}
		}
	}
	// Supplement from artist-owned albums if songs lacked metadata.
	for _, alb := range albums {
		if len(genreFreq) == 0 {
			if g := strings.TrimSpace(alb.Genre); g != "" {
				genreFreq[g]++
			}
		}
		if len(years) == 0 && alb.Year > 0 {
			years = append(years, alb.Year)
		}
		if len(l1Freq) == 0 {
			l1, l2 := extractMediaDirLevels(s.currentCfg().MediaRoot, alb.DirPath)
			if l1 != "" {
				l1Freq[l1]++
			}
			if l2 != "" {
				l2Freq[l2]++
			}
		}
	}

	topGenre := mostFrequentKey(genreFreq)
	topL1 := mostFrequentKey(l1Freq)
	topL2 := mostFrequentKey(l2Freq)
	topAA := mostFrequentKey(aaFreq)
	if topAA == "" {
		topAA = strings.TrimSpace(ar.Name)
	}
	medYear := 0
	if len(years) > 0 {
		sort.Ints(years)
		medYear = years[len(years)/2]
	}
	avgDur := 240.0
	if durCount > 0 {
		avgDur = durSum / float64(durCount)
	}

	return &similarSeed{
		isArtistRadio:  true,
		artistID:       ar.ID,
		baseArtist:     db.NormalizeMeta(stripFeatSuffix(ar.Name)),
		albumArtist:    topAA,
		primaryGenre:   topGenre,
		genreTokens:    splitGenreTokens(topGenre),
		year:           medYear,
		durationSec:    avgDur,
		isInstrumental: len(songs) > 0 && vocalCount == 0,
		dirLevel1:      topL1,
		dirLevel2:      topL2,
	}, nil
}

func (s *Server) recommendSimilarSongs(user string, seed *similarSeed, count int) ([]db.SongRecord, db.SongUserPrefs, error) {
	var emptyPrefs db.SongUserPrefs
	maxID, err := s.store.GetMaxSongID()
	if err != nil || maxID == 0 {
		return nil, emptyPrefs, err
	}
	pivotID := int64(1)
	if maxID > 1 {
		pivotID = 1 + rand.Int64N(maxID)
	}

	candMap := make(map[int64]db.SongRecord, 360)
	inPlaylist := make(map[int64]bool)
	addCands := func(list []db.SongRecord, markPlaylist bool) {
		for _, sg := range list {
			if _, exists := candMap[sg.ID]; !exists {
				candMap[sg.ID] = sg
			}
			if markPlaylist {
				inPlaylist[sg.ID] = true
			}
		}
	}

	// Bucket A: User playlist co-occurrence (strongest human taste signal).
	if plSongs, err := s.store.ListPlaylistCooccurringSongs(user, seed.song, seed.artistID, 60); err == nil {
		addCands(plSongs, true)
	}

	// Bucket B: Same artist & album_artist collaborator recall.
	if seed.artistID > 0 {
		if arSongs, err := s.store.ListSongsByArtistPivot(seed.artistID, seed.albumArtist, pivotID, 80); err == nil {
			addCands(arSongs, false)
		}
	}

	// Bucket C: Directory neighborhood recall (level-2 subfolder + level-1 category folder).
	if seed.dirLevel2 != "" {
		if d2Songs, err := s.store.ListSongsByDirPrefixPivot(seed.dirLevel2, pivotID, 60); err == nil {
			addCands(d2Songs, false)
		}
	}
	if seed.dirLevel1 != "" && seed.dirLevel1 != seed.dirLevel2 {
		if d1Songs, err := s.store.ListSongsByDirPrefixPivot(seed.dirLevel1, pivotID, 80); err == nil {
			addCands(d1Songs, false)
		}
	}

	// Bucket D: Same genre recall via idx_songs_genre_id + ID pivot.
	if seed.primaryGenre != "" {
		if gSongs, err := s.store.ListSongsByGenrePivot(seed.primaryGenre, pivotID, 120); err == nil {
			addCands(gSongs, false)
		}
	}

	// Bucket E: Fallback if candidate pool is thin.
	minPool := count * 2
	if minPool < 40 {
		minPool = 40
	}
	if len(candMap) < minPool {
		fromY, toY := 0, 0
		if seed.year > 0 {
			fromY, toY = seed.year-5, seed.year+5
		}
		if fbSongs, err := s.store.ListSongsByYearRangePivot(fromY, toY, pivotID, minPool); err == nil {
			addCands(fbSongs, false)
		}
	}
	if len(candMap) < count {
		if fbAny, err := s.store.ListSongsByYearRangePivot(0, 0, pivotID, count*2); err == nil {
			addCands(fbAny, false)
		}
	}

	// Batch-load album dir_paths and candidate-only user preferences (O(candidates), no full library scan).
	albumIDSet := make(map[int64]bool, len(candMap))
	albumIDs := make([]int64, 0, len(candMap))
	candSlice := make([]db.SongRecord, 0, len(candMap))
	for _, sg := range candMap {
		candSlice = append(candSlice, sg)
		if !albumIDSet[sg.AlbumID] {
			albumIDSet[sg.AlbumID] = true
			albumIDs = append(albumIDs, sg.AlbumID)
		}
	}
	albumDirMap, _ := s.store.LookupAlbumDirPaths(albumIDs)
	prefs, _ := s.store.LookupSongUserPrefsForSongs(user, candSlice)

	// Phase 2: Hard filtering & multi-dimensional scoring.
	scored := make([]scoredCandidate, 0, len(candMap))
	for _, cand := range candSlice {
		if !passesSimilarHygiene(seed, cand, prefs.Ratings[cand.ID]) {
			continue
		}
		score := scoreSimilarCandidate(seed, cand, s.currentCfg().MediaRoot, albumDirMap[cand.AlbumID], inPlaylist[cand.ID], prefs.Starred[cand.ID] != "", prefs.Ratings[cand.ID], prefs.Stats[cand.ID].PlayCount)
		// Controlled jitter (±8 pts) so repeated "Start Radio" calls feel fresh within the same neighborhood.
		jitter := (rand.Float64()*2.0 - 1.0) * 8.0
		scored = append(scored, scoredCandidate{
			song:        cand,
			score:       score,
			jitterScore: score + jitter,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].jitterScore != scored[j].jitterScore {
			return scored[i].jitterScore > scored[j].jitterScore
		}
		return scored[i].song.ID < scored[j].song.ID
	})

	// Phase 3: Quota selection + anti-clumping interleaving.
	selected := selectWithQuotas(seed, scored, count)
	return interleaveSimilarSongs(selected), prefs, nil
}

func (s *Server) similarSongsToChildren(r *http.Request, songs []db.SongRecord, prefs db.SongUserPrefs) []Child {
	if len(songs) == 0 {
		return nil
	}
	albumIDSet := make(map[int64]bool, len(songs))
	albumIDs := make([]int64, 0, len(songs))
	for _, sg := range songs {
		if !albumIDSet[sg.AlbumID] {
			albumIDSet[sg.AlbumID] = true
			albumIDs = append(albumIDs, sg.AlbumID)
		}
	}
	coverMap, _ := s.store.LookupAlbumCoverIDs(albumIDs)
	whitelisted := s.isWhitelisted(r)
	out := make([]Child, 0, len(songs))
	for _, sg := range songs {
		c := s.toChild(sg, coverMap[sg.AlbumID], whitelisted)
		if ts, ok := prefs.Starred[sg.ID]; ok {
			c.Starred = ts
		}
		if rt, ok := prefs.Ratings[sg.ID]; ok {
			c.UserRating = rt
		}
		if ps, ok := prefs.Stats[sg.ID]; ok {
			c.PlayCount = ps.PlayCount
			c.Played = ps.LastPlayedAt
		}
		out = append(out, c)
	}
	return out
}

func passesSimilarHygiene(seed *similarSeed, cand db.SongRecord, userRating int) bool {
	// 1. Never return the seed song itself.
	if seed.song != nil && cand.ID == seed.song.ID {
		return false
	}
	// 2. Never recommend tracks explicitly rated 1 or 2 stars.
	if userRating == 1 || userRating == 2 {
		return false
	}
	// 3. Exclude same-song variants (e.g. Live Edit / Remastered / Off Vocal of the seed track).
	if seed.baseTitle != "" {
		candBaseTitle := db.NormalizeMeta(stripTitleFallback(cand.Title))
		candBaseArtist := db.NormalizeMeta(stripFeatSuffix(cand.Artist))
		if candBaseTitle == seed.baseTitle && (cand.ArtistID == seed.artistID || (seed.baseArtist != "" && candBaseArtist == seed.baseArtist)) {
			return false
		}
	}
	// 4. Vocal seed excludes explicit Off Vocal / Karaoke / Instrumental tracks.
	if !seed.isInstrumental && isInstrumentalTitle(cand.Title) {
		return false
	}
	// 5. Duration hygiene: skip ultra-short skits/intros (<45s) unless seed itself is short.
	if seed.durationSec >= 60 && cand.DurationSec > 0 && cand.DurationSec < 45 {
		return false
	}
	return true
}

func scoreSimilarCandidate(seed *similarSeed, cand db.SongRecord, mediaRoot, candDir string, inPlaylist, starred bool, rating, playCount int) float64 {
	var score float64

	// 1. Playlist co-occurrence (+35)
	if inPlaylist {
		score += 35
	}

	// 2. Artist / collaborator affinity
	candBaseArtist := db.NormalizeMeta(stripFeatSuffix(cand.Artist))
	switch {
	case seed.artistID > 0 && cand.ArtistID == seed.artistID:
		if seed.albumID > 0 && cand.AlbumID == seed.albumID {
			score += 18 // Same album: slightly lower than other albums by the same artist
		} else {
			score += 28 // Same artist, different album
		}
	case (seed.baseArtist != "" && candBaseArtist == seed.baseArtist) ||
		(seed.albumArtist != "" && !strings.EqualFold(seed.albumArtist, "Various Artists") && strings.EqualFold(strings.TrimSpace(cand.AlbumArtist), seed.albumArtist)):
		score += 24 // Collaborator / shared album_artist / circle
	}

	// 3. Directory neighborhood affinity
	if candDir != "" && (seed.dirLevel1 != "" || seed.dirLevel2 != "") {
		cl1, cl2 := extractMediaDirLevels(mediaRoot, candDir)
		if seed.dirLevel2 != "" && cl2 == seed.dirLevel2 {
			score += 22
		} else if seed.dirLevel1 != "" && cl1 == seed.dirLevel1 {
			score += 14
		}
	}

	// 4. Genre affinity
	if seed.primaryGenre != "" && strings.TrimSpace(cand.Genre) != "" {
		if strings.EqualFold(seed.primaryGenre, strings.TrimSpace(cand.Genre)) {
			score += 20
		} else if len(seed.genreTokens) > 0 {
			for tok := range splitGenreTokens(cand.Genre) {
				if seed.genreTokens[tok] {
					score += 12
					break
				}
			}
		}
	}

	// 5. Era / year closeness
	if seed.year > 0 && cand.Year > 0 {
		diff := seed.year - cand.Year
		if diff < 0 {
			diff = -diff
		}
		switch {
		case diff <= 2:
			score += 8
		case diff <= 5:
			score += 5
		case diff <= 10:
			score += 2
		}
	}

	// 6. Duration / pacing similarity
	if seed.durationSec > 0 && cand.DurationSec > 0 {
		ratio := cand.DurationSec / seed.durationSec
		if ratio >= 0.7 && ratio <= 1.4 {
			score += 5
		} else if seed.durationSec < 360 && cand.DurationSec > 900 {
			score -= 15 // Penalize >15m continuous mixes in normal song radios
		}
	}

	// 7. User preference boost
	if starred || rating == 5 {
		score += 10
	} else if rating == 4 {
		score += 6
	}
	if playCount > 0 {
		score += 3
	}

	return score
}

func selectWithQuotas(seed *similarSeed, scored []scoredCandidate, count int) []db.SongRecord {
	if len(scored) == 0 || count <= 0 {
		return nil
	}

	maxSeedAlbum := max(1, int(math.Round(float64(count)*0.10)))
	seedArtistRatio := 0.30
	if seed.isArtistRadio {
		seedArtistRatio = 0.40
	}
	maxSeedArtist := max(2, int(math.Round(float64(count)*seedArtistRatio)))
	maxOtherArtist := max(2, int(math.Round(float64(count)*0.15)))
	maxOtherAlbum := 3
	if count < 10 {
		maxOtherAlbum = 2
	}

	selected := make([]db.SongRecord, 0, min(count, len(scored)))
	picked := make(map[int64]bool, count)
	artistCount := make(map[int64]int)
	albumCount := make(map[int64]int)

	// Pass 1: enforce diversity quotas.
	for _, sc := range scored {
		if len(selected) >= count {
			break
		}
		sg := sc.song
		if seed.albumID > 0 && sg.AlbumID == seed.albumID && albumCount[sg.AlbumID] >= maxSeedAlbum {
			continue
		}
		if seed.artistID > 0 && sg.ArtistID == seed.artistID {
			if artistCount[sg.ArtistID] >= maxSeedArtist {
				continue
			}
		} else {
			if artistCount[sg.ArtistID] >= maxOtherArtist {
				continue
			}
			if albumCount[sg.AlbumID] >= maxOtherAlbum {
				continue
			}
		}
		selected = append(selected, sg)
		picked[sg.ID] = true
		artistCount[sg.ArtistID]++
		albumCount[sg.AlbumID]++
	}

	// Pass 2: relax quotas only if pool was too small to fill count.
	if len(selected) < count {
		for _, sc := range scored {
			if len(selected) >= count {
				break
			}
			if picked[sc.song.ID] {
				continue
			}
			selected = append(selected, sc.song)
			picked[sc.song.ID] = true
		}
	}
	return selected
}

// interleaveSimilarSongs reorders selected songs greedily to avoid back-to-back tracks
// from the same artist or album while preserving high-relevance ordering.
func interleaveSimilarSongs(songs []db.SongRecord) []db.SongRecord {
	if len(songs) <= 2 {
		return songs
	}
	remaining := make([]db.SongRecord, len(songs))
	copy(remaining, songs)
	out := make([]db.SongRecord, 0, len(songs))

	for len(remaining) > 0 {
		pickIdx := 0
		if len(out) > 0 {
			prev := out[len(out)-1]
			foundDiffBoth := -1
			foundDiffAlbum := -1
			for i, cand := range remaining {
				if cand.ArtistID != prev.ArtistID && cand.AlbumID != prev.AlbumID {
					foundDiffBoth = i
					break
				}
				if foundDiffAlbum == -1 && cand.AlbumID != prev.AlbumID {
					foundDiffAlbum = i
				}
			}
			if foundDiffBoth >= 0 {
				pickIdx = foundDiffBoth
			} else if foundDiffAlbum >= 0 {
				pickIdx = foundDiffAlbum
			}
		}
		out = append(out, remaining[pickIdx])
		remaining = append(remaining[:pickIdx], remaining[pickIdx+1:]...)
	}
	return out
}

// extractMediaDirLevels returns the 1st-level category directory and 2nd-level artist/substyle
// directory under mediaRoot. Returns empty strings if albumDir sits directly under mediaRoot.
func extractMediaDirLevels(mediaRoot, albumDir string) (lvl1, lvl2 string) {
	mediaRoot = strings.TrimSpace(mediaRoot)
	albumDir = strings.TrimSpace(albumDir)
	if mediaRoot == "" || albumDir == "" {
		return "", ""
	}
	rel, err := filepath.Rel(mediaRoot, albumDir)
	if err != nil {
		return "", ""
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || strings.HasPrefix(rel, "..") {
		return "", ""
	}
	var segs []string
	for _, p := range strings.Split(rel, "/") {
		if p != "" && p != "." {
			segs = append(segs, p)
		}
	}
	if len(segs) < 2 {
		return "", ""
	}
	rootClean := filepath.ToSlash(filepath.Clean(mediaRoot))
	lvl1 = rootClean + "/" + segs[0]
	if len(segs) >= 3 {
		lvl2 = lvl1 + "/" + segs[1]
	} else {
		// 2-level path like /music/Electronic/Mix: lvl1=/music/Electronic, lvl2=/music/Electronic/Mix
		lvl2 = lvl1 + "/" + segs[1]
	}
	return lvl1, lvl2
}

func splitGenreTokens(genre string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.FieldsFunc(genre, func(r rune) bool {
		return r == '/' || r == ';' || r == ',' || r == '|'
	}) {
		tok := strings.ToLower(strings.TrimSpace(part))
		if tok != "" {
			out[tok] = true
		}
	}
	return out
}

func mostFrequentKey(m map[string]int) string {
	bestKey := ""
	bestCount := 0
	for k, v := range m {
		if v > bestCount || (v == bestCount && k < bestKey) {
			bestKey = k
			bestCount = v
		}
	}
	return bestKey
}
