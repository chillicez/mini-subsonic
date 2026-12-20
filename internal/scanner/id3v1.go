package scanner

import (
	"bytes"
	"io"
	"os"
	"strings"
)

// applyID3v1Fallback fixes garbled ID3v1 tags on MP3 files when ffprobe replaces
// non-UTF-8 bytes (typically GBK/GB18030 or Shift-JIS) with U+FFFD in its JSON output.
func applyID3v1Fallback(path string, res *ProbeResult) {
	if res == nil || res.Suffix != "mp3" {
		return
	}
	if !needsID3v1Fallback(res.Tags) {
		return
	}

	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.Size() < 128 {
		return
	}
	if _, err := f.Seek(-128, io.SeekEnd); err != nil {
		return
	}
	var buf [128]byte
	if _, err := io.ReadFull(f, buf[:]); err != nil {
		return
	}
	if string(buf[0:3]) != "TAG" {
		return
	}

	commentEnd := 127
	if buf[125] == 0 && buf[126] != 0 {
		// ID3v1.1: byte 125 is zero, byte 126 is track number.
		commentEnd = 125
	}

	rawTitle := trimID3v1Field(buf[3:33])
	rawArtist := trimID3v1Field(buf[33:63])
	rawAlbum := trimID3v1Field(buf[63:93])
	rawComment := trimID3v1Field(buf[97:commentEnd])

	// Join all fields with LF so the CJK encoding detector has full context across
	// title/artist/album/comment and picks one consistent encoding for the file.
	combined := bytes.Join([][]byte{rawTitle, rawArtist, rawAlbum, rawComment}, []byte{'\n'})
	if len(bytes.TrimSpace(combined)) == 0 {
		return
	}

	decoded, _, _ := decodeCueText(combined)
	parts := strings.Split(decoded, "\n")
	if len(parts) != 4 {
		return
	}

	applyIfGarbled := func(key, val string) {
		val = strings.TrimSpace(val)
		if val == "" || strings.ContainsRune(val, '\ufffd') {
			return
		}
		existing := res.Tags[key]
		if existing == "" || strings.ContainsRune(existing, '\ufffd') {
			res.Tags[key] = val
		}
	}

	applyIfGarbled("title", parts[0])
	applyIfGarbled("artist", parts[1])
	applyIfGarbled("album", parts[2])
	applyIfGarbled("comment", parts[3])
}

// applyLatin1CJKFallback recovers ID3v2 tags where legacy tools stored raw Shift-JIS
// or GB18030/GBK bytes with the ISO-8859-1 (0x00) encoding flag. Because ISO-8859-1 maps
// every byte 0x00..0xFF cleanly to U+0000..U+00FF without U+FFFD, ffprobe emits C1 control
// characters (U+0080..U+009F) that never appear in genuine Western European text.
func applyLatin1CJKFallback(res *ProbeResult) {
	if res == nil || len(res.Tags) == 0 {
		return
	}

	keys := []string{"title", "artist", "album", "album_artist", "albumartist", "comment", "genre"}
	var targetKeys []string
	var rawFields [][]byte
	for _, k := range keys {
		val := res.Tags[k]
		if !looksLikeMisencodedLatin1(val) {
			continue
		}
		b := make([]byte, 0, len(val))
		for _, r := range val {
			if r == '\r' || r == '\n' {
				b = append(b, ' ')
			} else {
				b = append(b, byte(r))
			}
		}
		targetKeys = append(targetKeys, k)
		rawFields = append(rawFields, b)
	}
	if len(targetKeys) == 0 {
		return
	}

	// Join affected fields so the CJK detector picks one consistent encoding across the file.
	combined := bytes.Join(rawFields, []byte{'\n'})
	decoded, _, transcoded := decodeCueText(combined)
	if !transcoded {
		return
	}
	parts := strings.Split(decoded, "\n")
	if len(parts) != len(targetKeys) {
		return
	}
	for i, k := range targetKeys {
		val := strings.TrimSpace(parts[i])
		if val == "" || strings.ContainsRune(val, '\ufffd') {
			continue
		}
		res.Tags[k] = val
	}
}

func looksLikeMisencodedLatin1(s string) bool {
	if s == "" {
		return false
	}
	hasC1 := false
	for _, r := range s {
		if r > 0xFF {
			return false
		}
		if r >= 0x80 && r <= 0x9F {
			hasC1 = true
		}
	}
	return hasC1
}

func needsID3v1Fallback(tags map[string]string) bool {
	for _, k := range []string{"title", "artist", "album", "comment"} {
		if strings.ContainsRune(tags[k], '\ufffd') {
			return true
		}
	}
	return false
}

func trimID3v1Field(b []byte) []byte {
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	b = bytes.TrimSpace(b)
	b = bytes.ReplaceAll(b, []byte{'\r'}, []byte{' '})
	b = bytes.ReplaceAll(b, []byte{'\n'}, []byte{' '})
	return b
}
