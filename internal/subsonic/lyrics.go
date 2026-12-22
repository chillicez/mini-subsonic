package subsonic

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mini-subsonic/internal/db"
	"mini-subsonic/internal/scanner"
)

var (
	lrcTimeRe   = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)
	lrcOffsetRe = regexp.MustCompile(`(?i)^\[offset:\s*([+-]?\d+)\s*\]$`)
	lrcMetaRe   = regexp.MustCompile(`^\[[a-zA-Z]+:.*\]$`)
)

func (s *Server) handleGetLyrics(w http.ResponseWriter, r *http.Request) {
	artist := strings.TrimSpace(r.FormValue("artist"))
	title := strings.TrimSpace(r.FormValue("title"))

	resp := okResponse()
	lyrics := &Lyrics{Artist: artist, Title: title}

	if title != "" {
		song, err := s.store.FindSongByArtistTitle(artist, title)
		if err == nil && song == nil && artist != "" {
			song, err = s.store.FindSongByArtistTitle("", title)
		}
		if err == nil && song != nil {
			if raw := s.loadSongLyrics(r.Context(), song); raw != "" {
				lyrics.Artist = song.Artist
				lyrics.Title = song.Title
				lyrics.Value = normalizeLRCOffset(raw)
			}
		}
	}

	resp.Lyrics = lyrics
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetLyricsBySongId(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	list := &LyricsList{}

	if id, ok := parseIDParam(r.FormValue("id")); ok {
		if song, err := s.store.GetSongByID(id); err == nil && song != nil {
			if raw := s.loadSongLyrics(r.Context(), song); raw != "" {
				normalized := normalizeLRCOffset(raw)
				list.StructuredLyrics = []StructuredLyrics{
					parseStructuredLyrics(normalized, song.Artist, song.Title),
				}
			}
		}
	}

	resp.LyricsList = list
	s.writeResponse(w, r, resp)
}

// loadSongLyrics resolves lyrics for a song:
//   - For CUE-split tracks:
//     1. Container tag matching *track%02d*lyrics* (exact track number, e.g. Cue_track01_lyrics).
//     2. External <title>.lrc in the song's directory (case-insensitive).
//   - For normal single-file tracks:
//     1. Embedded LYRICS tag from the audio file via ffprobe.
//     2. External <title>.lrc or <audio_stem>.lrc in the song's directory (case-insensitive).
func (s *Server) loadLocalAndCachedLyrics(ctx context.Context, song *db.SongRecord) string {
	if probe, err := s.probeCache.ProbeFile(ctx, song.SourcePath); err == nil && probe != nil {
		if song.IsCueTrack {
			if raw := extractCueTrackLyricsTag(probe, song.TrackNo); raw != "" {
				return raw
			}
		} else {
			if raw := extractLyricsTag(probe); raw != "" {
				return raw
			}
		}
	}
	if raw := findExternalLRC(song); raw != "" {
		return raw
	}
	if raw := s.readCachedLyrics(song); raw != "" {
		return raw
	}
	return ""
}

func (s *Server) loadSongLyrics(ctx context.Context, song *db.SongRecord) string {
	if probe, err := s.probeCache.ProbeFile(ctx, song.SourcePath); err == nil && probe != nil {
		if song.IsCueTrack {
			if raw := extractCueTrackLyricsTag(probe, song.TrackNo); raw != "" {
				return raw
			}
		} else {
			if raw := extractLyricsTag(probe); raw != "" {
				return raw
			}
		}
	}
	if raw := findExternalLRC(song); raw != "" {
		return raw
	}
	if cached, modTime, ok := s.readCachedLyricsMeta(song); ok {
		if !s.shouldRefreshCachedLyrics(cached, modTime) {
			return cached
		}
		// Cached lyrics exceeded refresh TTL (7d plain / 90d synced) with online lyrics enabled:
		// attempt online upgrade/comparison (always falls back to cached).
		return s.fetchOnlineLyrics(ctx, song)
	}
	if raw := s.fetchOnlineLyrics(ctx, song); raw != "" {
		return raw
	}
	return ""
}

// extractCueTrackLyricsTag matches a container tag key containing both "track%02d" and "lyrics"
// (case-insensitive, e.g. "Cue_track01_lyrics", "cue_track07_lyrics").
func extractCueTrackLyricsTag(p *scanner.ProbeResult, trackNo int) string {
	if trackNo <= 0 {
		return ""
	}
	needle := fmt.Sprintf("track%02d", trackNo)
	var keys []string
	for k := range p.Tags {
		if strings.Contains(k, needle) && strings.Contains(k, "lyrics") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(p.Tags[k]); v != "" {
			return strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\r", "\n")
		}
	}
	return ""
}

func findExternalLRC(song *db.SongRecord) string {
	dir := filepath.Dir(song.SourcePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	byLower := make(map[string]string)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.EqualFold(filepath.Ext(name), ".lrc") {
			byLower[strings.ToLower(name)] = filepath.Join(dir, name)
		}
	}
	if len(byLower) == 0 {
		return ""
	}

	var candidates []string
	if t := strings.TrimSpace(song.Title); t != "" {
		candidates = append(candidates, strings.ToLower(t+".lrc"))
	}
	if !song.IsCueTrack {
		base := filepath.Base(song.SourcePath)
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		if stem != "" {
			candidates = append(candidates, strings.ToLower(stem+".lrc"))
		}
	}

	for _, cand := range candidates {
		if p, ok := byLower[cand]; ok {
			if data, err := os.ReadFile(p); err == nil && len(data) > 0 {
				text, _, _ := scanner.DecodeText(data)
				text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
				if text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func extractLyricsTag(p *scanner.ProbeResult) string {
	if v := p.Tag("lyrics", "unsyncedlyrics", "lyrics-eng", "lyrics-jpn", "lyrics-chi", "lyrics-zho", "©lyr"); v != "" {
		return strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\r", "\n")
	}
	var keys []string
	for k := range p.Tags {
		if strings.HasPrefix(k, "lyrics") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(p.Tags[k]); v != "" {
			return strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\r", "\n")
		}
	}
	return ""
}

// normalizeLRCOffset applies any [offset:±ms] tag directly to every [mm:ss.xx] timestamp
// (per LRC spec: adjusted = orig - offset, clamped >= 0) and removes the [offset:...] line
// so clients that ignore [offset] still render synced lyrics accurately.
func normalizeLRCOffset(raw string) string {
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(raw, "\n")

	var offsetMs int64
	hasOffset := false
	for _, line := range lines {
		if m := lrcOffsetRe.FindStringSubmatch(strings.TrimSpace(line)); len(m) == 2 {
			if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				offsetMs = v
				hasOffset = true
				break
			}
		}
	}
	if !hasOffset || offsetMs == 0 {
		return raw
	}

	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if lrcOffsetRe.MatchString(strings.TrimSpace(line)) {
			continue
		}
		replaced := lrcTimeRe.ReplaceAllStringFunc(line, func(tok string) string {
			ms := parseLRCTokenMs(tok)
			adj := ms - offsetMs
			if adj < 0 {
				adj = 0
			}
			mm := adj / 60000
			ss := (adj % 60000) / 1000
			cs := (adj % 1000) / 10
			return fmt.Sprintf("[%02d:%02d.%02d]", mm, ss, cs)
		})
		out = append(out, replaced)
	}
	return strings.Join(out, "\n")
}

func parseLRCTokenMs(tok string) int64 {
	m := lrcTimeRe.FindStringSubmatch(tok)
	if len(m) < 3 {
		return 0
	}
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
	return int64(mm*60+ss)*1000 + int64(ms)
}

func parseStructuredLyrics(raw, artist, title string) StructuredLyrics {
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	sl := StructuredLyrics{
		DisplayArtist: artist,
		DisplayTitle:  title,
		Lang:          "und",
	}

	var syncedLines []LyricsLine
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		matches := lrcTimeRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(lrcTimeRe.ReplaceAllString(line, ""))
		for _, m := range matches {
			startMs := parseLRCTokenMs(line[m[0]:m[1]])
			syncedLines = append(syncedLines, LyricsLine{Start: &startMs, Value: text})
		}
	}

	if len(syncedLines) > 0 {
		sort.SliceStable(syncedLines, func(i, j int) bool {
			return *syncedLines[i].Start < *syncedLines[j].Start
		})
		sl.Synced = true
		sl.Line = syncedLines
		return sl
	}

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if lrcMetaRe.MatchString(trimmed) {
			continue
		}
		sl.Line = append(sl.Line, LyricsLine{Value: trimmed})
	}
	return sl
}
