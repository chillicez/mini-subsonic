package scanner

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
)

type CueTrack struct {
	TrackNo     int
	Title       string
	Performer   string
	StartSec    float64
	EndSec      float64
	DurationSec float64
	hasIndex01  bool
}

type CueSheet struct {
	Title     string
	Performer string
	Year      int
	Genre     string
	DiscNo    int
	Tracks    []CueTrack
}

// ParseEmbeddedCue parses an embedded CUE sheet string:
// - Normalizes CRLF/CR line endings to LF
// - Ignores FILE "..." directives (binds directly to container audio file)
// - Uses INDEX 01 (MM:SS:FF at 75 frames/sec) as start_sec and ignores INDEX 00 pregap
// - Sets end_sec to next track's INDEX 01 (or totalDurationSec for the last track)
func ParseEmbeddedCue(raw string, totalDurationSec float64) (*CueSheet, error) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")

	sheet := &CueSheet{}
	var cur *CueTrack

	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "FILE "):
			// Embedded CUE: always ignore FILE directive and use the container audio file itself.
			continue

		case strings.HasPrefix(upper, "REM "):
			rest := strings.TrimSpace(line[4:])
			upperRest := strings.ToUpper(rest)
			if strings.HasPrefix(upperRest, "DATE ") {
				if y := parseYear(strings.TrimSpace(rest[5:])); y > 0 && sheet.Year == 0 {
					sheet.Year = y
				}
			} else if strings.HasPrefix(upperRest, "GENRE ") {
				g := unquoteCueValue(strings.TrimSpace(rest[6:]))
				if g != "" && sheet.Genre == "" {
					sheet.Genre = g
				}
			} else if strings.HasPrefix(upperRest, "DISCNUMBER ") {
				if d := parseSlashInt(unquoteCueValue(strings.TrimSpace(rest[11:])), 0); d > 0 && sheet.DiscNo == 0 {
					sheet.DiscNo = d
				}
			}

		case strings.HasPrefix(upper, "TRACK "):
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				num, err := strconv.Atoi(fields[1])
				if err != nil {
					continue
				}
				if cur != nil && cur.hasIndex01 {
					sheet.Tracks = append(sheet.Tracks, *cur)
				}
				cur = &CueTrack{TrackNo: num}
			}

		case strings.HasPrefix(upper, "TITLE "):
			val := unquoteCueValue(strings.TrimSpace(line[6:]))
			if cur == nil {
				sheet.Title = val
			} else {
				cur.Title = val
			}

		case strings.HasPrefix(upper, "PERFORMER "):
			val := unquoteCueValue(strings.TrimSpace(line[10:]))
			if cur == nil {
				sheet.Performer = val
			} else {
				cur.Performer = val
			}

		case strings.HasPrefix(upper, "INDEX "):
			if cur == nil {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			// Only use INDEX 01; skip INDEX 00 (pregap) to avoid track bleed.
			if fields[1] != "01" {
				continue
			}
			sec, err := parseCueTimestamp(fields[2])
			if err != nil {
				return nil, fmt.Errorf("track %02d invalid INDEX 01 %q: %w", cur.TrackNo, fields[2], err)
			}
			cur.StartSec = sec
			cur.hasIndex01 = true
		}
	}

	if cur != nil && cur.hasIndex01 {
		sheet.Tracks = append(sheet.Tracks, *cur)
	}
	if len(sheet.Tracks) == 0 {
		return nil, fmt.Errorf("no valid TRACK with INDEX 01 found in cuesheet")
	}

	for i := range sheet.Tracks {
		if sheet.Tracks[i].Performer == "" {
			sheet.Tracks[i].Performer = sheet.Performer
		}
		if sheet.Tracks[i].Title == "" {
			sheet.Tracks[i].Title = fmt.Sprintf("Track %02d", sheet.Tracks[i].TrackNo)
		}
		if i+1 < len(sheet.Tracks) {
			sheet.Tracks[i].EndSec = sheet.Tracks[i+1].StartSec
		} else {
			sheet.Tracks[i].EndSec = totalDurationSec
		}
		dur := sheet.Tracks[i].EndSec - sheet.Tracks[i].StartSec
		if dur < 0 {
			dur = 0
		}
		sheet.Tracks[i].DurationSec = dur
	}

	return sheet, nil
}

func unquoteCueValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// parseCueTimestamp converts MM:SS:FF (75 frames per second) to seconds.
func parseCueTimestamp(ts string) (float64, error) {
	parts := strings.Split(ts, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("expected MM:SS:FF")
	}
	mm, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, err
	}
	ss, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, err
	}
	ff, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0, err
	}
	return float64(mm*60+ss) + float64(ff)/75.0, nil
}

// decodeCueText detects and decodes CUE file bytes into UTF-8 without modifying the source file:
//  1. UTF-8 / UTF-16 LE & BE (with or without BOM) -> decoded directly.
//  2. Non-UTF-8 bytes (which would render as mojibake) -> tries Shift-JIS and GB18030 (GB2312/GBK),
//     picks the higher-scoring decoded text, and returns transcoded=true.
func decodeCueText(data []byte) (text string, encoding string, transcoded bool) {
	// 1. Explicit BOM checks
	if len(data) >= 3 && data[0] == 0xef && data[1] == 0xbb && data[2] == 0xbf {
		body := data[3:]
		if utf8.Valid(body) {
			return string(body), "utf-8-bom", false
		}
		data = body
	}
	if len(data) >= 2 {
		if data[0] == 0xff && data[1] == 0xfe {
			return decodeUTF16(data[2:], binary.LittleEndian), "utf-16le-bom", false
		}
		if data[0] == 0xfe && data[1] == 0xff {
			return decodeUTF16(data[2:], binary.BigEndian), "utf-16be-bom", false
		}
	}

	// 2. BOM-less UTF-16 LE / BE heuristic (CUE files contain abundant ASCII keywords like TRACK/TITLE/INDEX)
	if len(data) >= 8 && len(data)%2 == 0 {
		sample := data
		if len(sample) > 512 {
			sample = sample[:512]
		}
		pairs := len(sample) / 2
		evenZeros, oddZeros := 0, 0
		for i := 0; i < len(sample); i += 2 {
			if sample[i] == 0 {
				evenZeros++
			}
			if sample[i+1] == 0 {
				oddZeros++
			}
		}
		if oddZeros > pairs/3 && evenZeros == 0 {
			return decodeUTF16(data, binary.LittleEndian), "utf-16le", false
		}
		if evenZeros > pairs/3 && oddZeros == 0 {
			return decodeUTF16(data, binary.BigEndian), "utf-16be", false
		}
	}

	// 3. Valid UTF-8 without BOM
	if utf8.Valid(data) {
		return string(data), "utf-8", false
	}

	// 4. Not valid UTF-8 (would display as garbled): try Shift-JIS vs GB18030 (GB2312/GBK)
	sjisBytes, sjisErr := japanese.ShiftJIS.NewDecoder().Bytes(data)
	gbBytes, gbErr := simplifiedchinese.GB18030.NewDecoder().Bytes(data)

	sjisText := string(sjisBytes)
	gbText := string(gbBytes)
	sjisScore := scoreDecodedCue(sjisText, sjisErr)
	gbScore := scoreDecodedCue(gbText, gbErr)

	if gbScore > sjisScore {
		return gbText, "gb18030", true
	}
	return sjisText, "shift_jis", true
}

func scoreDecodedCue(s string, decErr error) int {
	score := 0
	if decErr != nil {
		score -= 200
	}
	for _, r := range s {
		switch {
		case r == '\uFFFD':
			score -= 100
		case (r < 0x20 && r != '\t' && r != '\r' && r != '\n') || (r >= 0x7f && r <= 0x9f):
			score -= 50
		case (r >= 0x3040 && r <= 0x309F) || (r >= 0x30A0 && r <= 0x30FF):
			// Japanese Hiragana & full-width Katakana: strong Shift-JIS indicator
			score += 10
		case r >= 0x4E00 && r <= 0x9FFF:
			// CJK Unified Ideographs
			score += 3
		case (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF5E):
			// CJK punctuation & full-width ASCII
			score += 2
		case r >= 0xFF65 && r <= 0xFF9F:
			// Half-width Katakana: frequent artifact when GBK/GB2312 bytes are misread as Shift-JIS
			score -= 2
		}
	}
	return score
}

func decodeUTF16(b []byte, order binary.ByteOrder) string {
	n := len(b) / 2
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		u16[i] = order.Uint16(b[2*i : 2*i+2])
	}
	return string(utf16.Decode(u16))
}

func extractCueFileTarget(line string) string {
	rest := strings.TrimSpace(line[5:]) // strip "FILE "
	if rest == "" {
		return ""
	}
	if rest[0] == '"' {
		if end := strings.IndexByte(rest[1:], '"'); end >= 0 {
			return rest[1 : 1+end]
		}
	}
	fields := strings.Fields(rest)
	if len(fields) > 0 {
		return fields[0]
	}
	return ""
}

func cueBaseFilename(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

// ParseExternalCueForFile reads cuePath and checks whether it is a single-FILE CUE whose FILE
// directive matches targetAudioFilename (case-insensitive). Returns (sheet, matched, err).
func ParseExternalCueForFile(cuePath, targetAudioFilename string, totalDurationSec float64) (*CueSheet, bool, error) {
	sheet, target, err := parseExternalCueSingleFile(cuePath, totalDurationSec)
	if err != nil {
		return nil, false, err
	}
	if sheet == nil || !strings.EqualFold(target, targetAudioFilename) {
		return nil, false, nil
	}
	return sheet, true, nil
}

// parseExternalCueSingleFile reads and decodes cuePath once, returning (sheet, fileTarget, err)
// only when the CUE references a single FILE directive.
func parseExternalCueSingleFile(cuePath string, totalDurationSec float64) (*CueSheet, string, error) {
	data, err := os.ReadFile(cuePath)
	if err != nil {
		return nil, "", err
	}
	raw, encName, transcoded := decodeCueText(data)
	if transcoded {
		slog.Info("external CUE auto-transcoded to UTF-8 in memory", "cue_path", cuePath, "detected_encoding", encName)
	}

	norm := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	var fileTargets []string
	for _, line := range strings.Split(norm, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "FILE ") {
			if target := extractCueFileTarget(trimmed); target != "" {
				fileTargets = append(fileTargets, cueBaseFilename(target))
			}
		}
	}

	// Must reference exactly one audio file (multi-file CUEs do not match).
	if len(fileTargets) != 1 {
		return nil, "", nil
	}

	sheet, err := ParseEmbeddedCue(raw, totalDurationSec)
	if err != nil {
		return nil, fileTargets[0], err
	}
	return sheet, fileTargets[0], nil
}

// findMatchingExternalCue looks for an external CUE matching an audio file
// in strict priority order:
//  1. <filename>.cue (e.g. CDImage.ape.cue) matching <filename>
//  2. <stem>.cue (e.g. CDImage.cue) matching <filename>
//  3. (when allowWavFallback is true and <stem>.wav does not coexist in the same directory)
//     <filename>.cue or <stem>.cue matching original <stem>.wav (e.g. CDImage.wav)
//
// Each candidate CUE is read and parsed at most once.
func findMatchingExternalCue(audioPath string, totalDurationSec float64, allowWavFallback bool) (string, *CueSheet, bool) {
	dir := filepath.Dir(audioPath)
	base := filepath.Base(audioPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	wavTarget := stem + ".wav"

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, false
	}
	byLower := make(map[string]string, len(entries))
	wavExists := false
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.EqualFold(filepath.Ext(name), ".cue") {
			byLower[strings.ToLower(name)] = filepath.Join(dir, name)
		} else if strings.EqualFold(name, wavTarget) {
			wavExists = true
		}
	}

	candidates := []string{
		strings.ToLower(base + ".cue"),
		strings.ToLower(stem + ".cue"),
	}
	type parsedCandidate struct {
		cuePath string
		target  string
		sheet   *CueSheet
	}
	var parsed []parsedCandidate
	for _, cand := range candidates {
		cueFile, exists := byLower[cand]
		if !exists {
			continue
		}
		sheet, target, err := parseExternalCueSingleFile(cueFile, totalDurationSec)
		if err != nil {
			slog.Error("external CUE parse error", "audio_path", audioPath, "cue_path", cueFile, "err", err)
			continue
		}
		if sheet == nil || target == "" {
			continue
		}
		if strings.EqualFold(target, base) {
			return cueFile, sheet, true
		}
		parsed = append(parsed, parsedCandidate{cuePath: cueFile, target: target, sheet: sheet})
	}

	if allowWavFallback && !strings.EqualFold(base, wavTarget) {
		if wavExists {
			slog.Debug("skipping external CUE wav fallback because wav file coexists in directory",
				"audio_path", audioPath,
				"wav_file", wavTarget,
			)
			return "", nil, false
		}
		for _, pc := range parsed {
			if strings.EqualFold(pc.target, wavTarget) {
				return pc.cuePath, pc.sheet, true
			}
		}
	}
	return "", nil, false
}

// DecodeText decodes UTF-8, UTF-16 (with/without BOM), Shift-JIS, or GB18030 text bytes into UTF-8.
func DecodeText(data []byte) (text string, encoding string, transcoded bool) {
	return decodeCueText(data)
}
