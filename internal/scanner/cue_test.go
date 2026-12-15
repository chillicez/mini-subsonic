package scanner

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestParseEmbeddedCue(t *testing.T) {
	raw := "\ufeffREM GENRE Hard Rock\r\nREM DATE 2005\r\nPERFORMER \"Artist\"\r\nTITLE \"Album\"\r\n" +
		"FILE \"CDImage.wav\" WAVE\r\n" +
		"  TRACK 01 AUDIO\r\n    TITLE \"One\"\r\n    INDEX 01 00:00:00\r\n" +
		"  TRACK 02 AUDIO\r\n    TITLE \"Two\"\r\n    INDEX 00 03:46:29\r\n    INDEX 01 03:47:29\r\n" +
		"  TRACK 03 AUDIO\r\n    PERFORMER \"Guest\"\r\n    INDEX 01 07:41:15\r\n"

	sheet, err := ParseEmbeddedCue(raw, 600)
	if err != nil {
		t.Fatalf("ParseEmbeddedCue: %v", err)
	}
	if sheet.Title != "Album" || sheet.Performer != "Artist" || sheet.Year != 2005 || sheet.Genre != "Hard Rock" {
		t.Fatalf("unexpected sheet header: %+v", sheet)
	}
	if len(sheet.Tracks) != 3 {
		t.Fatalf("got %d tracks, want 3", len(sheet.Tracks))
	}

	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	// Track 2 must start at INDEX 01 (03:47:29 = 227 + 29/75 s), never at the INDEX 00 pregap.
	want2 := 227 + 29.0/75.0
	if !near(sheet.Tracks[1].StartSec, want2) || !near(sheet.Tracks[0].EndSec, want2) {
		t.Errorf("track 2 start=%v track 1 end=%v, want %v", sheet.Tracks[1].StartSec, sheet.Tracks[0].EndSec, want2)
	}
	if !near(sheet.Tracks[2].EndSec, 600) {
		t.Errorf("last track end=%v, want total duration 600", sheet.Tracks[2].EndSec)
	}
	if sheet.Tracks[2].Title != "Track 03" || sheet.Tracks[2].Performer != "Guest" {
		t.Errorf("track 3 defaults wrong: %+v", sheet.Tracks[2])
	}
	if sheet.Tracks[1].Performer != "Artist" {
		t.Errorf("track 2 should inherit album performer, got %q", sheet.Tracks[1].Performer)
	}
}

func TestParseEmbeddedCueNoTracks(t *testing.T) {
	if _, err := ParseEmbeddedCue("TITLE \"x\"\n", 100); err == nil {
		t.Fatal("expected error for cuesheet without tracks")
	}
}

func TestScanFingerprintStable(t *testing.T) {
	a := scanFingerprint(ScanOptions{EmbeddedCueFormats: map[string]bool{"wv": true, "tak": true, "flac": true}})
	b := scanFingerprint(ScanOptions{EmbeddedCueFormats: map[string]bool{"flac": true, "tak": true, "wv": true}})
	if a != b {
		t.Fatalf("fingerprint not order-independent: %q vs %q", a, b)
	}
	if a == scanFingerprint(ScanOptions{EmbeddedCueFormats: map[string]bool{"tak": true}}) {
		t.Fatal("fingerprint should change when formats change")
	}
	if a == scanFingerprint(ScanOptions{EmbeddedCueFormats: map[string]bool{"wv": true, "tak": true, "flac": true}, ReadExternalCue: true}) {
		t.Fatal("fingerprint should change when formats change")
	}
}

func TestBuildPendingSongsSkipUntaggedLossless(t *testing.T) {
	opts := ScanOptions{EmbeddedCueFormats: map[string]bool{"tak": true, "flac": true, "wv": true}, ReadExternalCue: false}

	// 1. Untagged lossless (.tak) without embedded CUE -> must be skipped (nil)
	untaggedTak := &ProbeResult{
		Path: "/music/alb/CDImage.tak", Suffix: "tak", AudioCodec: "tak",
		DurationSec: 3000, Tags: map[string]string{"encoder": "TAK 2.3.3"},
	}
	if got := buildPendingSongs(untaggedTak.Path, 100, 1000, untaggedTak, opts); len(got) != 0 {
		t.Fatalf("untagged lossless .tak without CUE: got %d songs, want 0", len(got))
	}

	// 2. Untagged ALAC (.m4a) without embedded CUE -> must be skipped
	untaggedAlac := &ProbeResult{
		Path: "/music/alb/image.m4a", Suffix: "m4a", AudioCodec: "alac",
		DurationSec: 3000, Tags: map[string]string{"major_brand": "M4A "},
	}
	if got := buildPendingSongs(untaggedAlac.Path, 100, 1000, untaggedAlac, opts); len(got) != 0 {
		t.Fatalf("untagged ALAC .m4a without CUE: got %d songs, want 0", len(got))
	}

	// 3. Tagged lossless (.flac) without embedded CUE -> indexed normally
	taggedFlac := &ProbeResult{
		Path: "/music/alb/01.flac", Suffix: "flac", AudioCodec: "flac",
		DurationSec: 200, Tags: map[string]string{"title": "Song 1", "artist": "Artist", "album": "Album"},
	}
	if got := buildPendingSongs(taggedFlac.Path, 100, 1000, taggedFlac, opts); len(got) != 1 {
		t.Fatalf("tagged lossless .flac: got %d songs, want 1", len(got))
	}

	// 4. Untagged lossless (.tak) WITH valid embedded CUE -> split & indexed normally
	cueTak := &ProbeResult{
		Path: "/music/alb/CDImage.tak", Suffix: "tak", AudioCodec: "tak",
		DurationSec: 300,
		Tags: map[string]string{
			"cuesheet": "TITLE \"Alb\"\nPERFORMER \"Art\"\nTRACK 01 AUDIO\n  TITLE \"T1\"\n  INDEX 01 00:00:00\n",
		},
	}
	if got := buildPendingSongs(cueTak.Path, 100, 1000, cueTak, opts); len(got) != 1 || !got[0].rec.IsCueTrack {
		t.Fatalf("untagged .tak with embedded CUE: got %+v, want 1 CUE track", got)
	}

	// 5. Lossy (.mp3) without title tag -> must be skipped
	untaggedMp3 := &ProbeResult{
		Path: "/music/alb/demo.mp3", Suffix: "mp3", AudioCodec: "mp3",
		DurationSec: 180, Tags: map[string]string{"artist": "OnlyArtist"},
	}
	if got := buildPendingSongs(untaggedMp3.Path, 100, 1000, untaggedMp3, opts); len(got) != 0 {
		t.Fatalf("lossy .mp3 without title: got %d songs, want 0", len(got))
	}

	// 6. Lossy (.mp3) with title tag -> indexed normally
	taggedMp3 := &ProbeResult{
		Path: "/music/alb/demo2.mp3", Suffix: "mp3", AudioCodec: "mp3",
		DurationSec: 180, Tags: map[string]string{"title": "Demo Song"},
	}
	if got := buildPendingSongs(taggedMp3.Path, 100, 1000, taggedMp3, opts); len(got) != 1 {
		t.Fatalf("lossy .mp3 with title: got %d songs, want 1", len(got))
	}
}

func TestExternalCueLookupRules(t *testing.T) {
	makeCue := func(fileRef, trackTitle string) string {
		return "TITLE \"ExtAlb\"\r\nPERFORMER \"ExtArt\"\r\nFILE \"" + fileRef + "\" WAVE\r\n" +
			"  TRACK 01 AUDIO\r\n    TITLE \"" + trackTitle + "\"\r\n    INDEX 01 00:00:00\r\n" +
			"  TRACK 02 AUDIO\r\n    TITLE \"Second\"\r\n    INDEX 01 02:00:00\r\n"
	}

	// Case 1: ReadExternalCue=false -> even with matching image.cue, untagged image.tak is skipped
	dir1 := t.TempDir()
	audio1 := filepath.Join(dir1, "image.tak")
	_ = os.WriteFile(filepath.Join(dir1, "image.cue"), []byte(makeCue("image.tak", "FromStemCue")), 0o644)
	untagged := &ProbeResult{Path: audio1, Suffix: "tak", AudioCodec: "tak", DurationSec: 300, Tags: map[string]string{}}
	if got := buildPendingSongs(audio1, 1, 100, untagged, ScanOptions{ReadExternalCue: false}); len(got) != 0 {
		t.Fatalf("Case 1 (disabled): got %d, want 0", len(got))
	}

	// Case 2: ReadExternalCue=true -> matches image.cue first
	got2 := buildPendingSongs(audio1, 1, 100, untagged, ScanOptions{ReadExternalCue: true})
	if len(got2) != 2 || got2[0].rec.Title != "FromStemCue" || !got2[0].rec.IsCueTrack {
		t.Fatalf("Case 2 (<stem>.cue match): got %+v", got2)
	}

	// Case 3: image.cue points to wrong file ("CDImage.wav"), falls back to image.tak.cue pointing to "image.tak"
	dir3 := t.TempDir()
	audio3 := filepath.Join(dir3, "image.tak")
	_ = os.WriteFile(filepath.Join(dir3, "image.cue"), []byte(makeCue("CDImage.wav", "WrongCue")), 0o644)
	_ = os.WriteFile(filepath.Join(dir3, "image.tak.cue"), []byte(makeCue("image.tak", "FromFullCue")), 0o644)
	untagged3 := &ProbeResult{Path: audio3, Suffix: "tak", AudioCodec: "tak", DurationSec: 300, Tags: map[string]string{}}
	got3 := buildPendingSongs(audio3, 1, 100, untagged3, ScanOptions{ReadExternalCue: true})
	if len(got3) != 2 || got3[0].rec.Title != "FromFullCue" {
		t.Fatalf("Case 3 (fallback to <filename>.cue): got %+v", got3)
	}

	// Case 4: Both image.cue and image.tak.cue point to wrong file -> skipped (0 songs)
	dir4 := t.TempDir()
	audio4 := filepath.Join(dir4, "image.tak")
	_ = os.WriteFile(filepath.Join(dir4, "image.cue"), []byte(makeCue("other.wav", "W1")), 0o644)
	_ = os.WriteFile(filepath.Join(dir4, "image.tak.cue"), []byte(makeCue("other.tak", "W2")), 0o644)
	untagged4 := &ProbeResult{Path: audio4, Suffix: "tak", AudioCodec: "tak", DurationSec: 300, Tags: map[string]string{}}
	if got := buildPendingSongs(audio4, 1, 100, untagged4, ScanOptions{ReadExternalCue: true}); len(got) != 0 {
		t.Fatalf("Case 4 (both mismatched): got %d, want 0", len(got))
	}

	// Case 5: Lossless file WITH tags ignores matching external image.cue
	tagged := &ProbeResult{
		Path: audio1, Suffix: "tak", AudioCodec: "tak", DurationSec: 300,
		Tags: map[string]string{"title": "SingleTrack", "artist": "Art", "album": "Alb"},
	}
	got5 := buildPendingSongs(audio1, 1, 100, tagged, ScanOptions{ReadExternalCue: true})
	if len(got5) != 1 || got5[0].rec.IsCueTrack || got5[0].rec.Title != "SingleTrack" {
		t.Fatalf("Case 5 (tagged ignores external CUE): got %+v", got5)
	}

	// Case 6: Lossless file WITH embedded CUE ignores external image.cue
	withEmb := &ProbeResult{
		Path: audio1, Suffix: "tak", AudioCodec: "tak", DurationSec: 300,
		Tags: map[string]string{"cuesheet": makeCue("CDImage.wav", "FromEmbedded")},
	}
	got6 := buildPendingSongs(audio1, 1, 100, withEmb, ScanOptions{
		EmbeddedCueFormats: map[string]bool{"tak": true},
		ReadExternalCue:    true,
	})
	if len(got6) != 2 || got6[0].rec.Title != "FromEmbedded" {
		t.Fatalf("Case 6 (embedded wins over external CUE): got %+v", got6)
	}
}
