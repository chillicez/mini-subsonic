package scanner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanFingerprintOmitsLosslessCueWhenExternalCueDisabled(t *testing.T) {
	opts1 := ScanOptions{ReadExternalCue: false, LossyCueMinMinutes: 30, LosslessCueMinMinutes: 12}
	opts2 := ScanOptions{ReadExternalCue: false, LossyCueMinMinutes: 30, LosslessCueMinMinutes: 20}
	if scanFingerprint(opts1) != scanFingerprint(opts2) {
		t.Fatalf("expected identical fingerprint when ReadExternalCue=false: %q vs %q",
			scanFingerprint(opts1), scanFingerprint(opts2))
	}

	opts3 := ScanOptions{ReadExternalCue: true, LossyCueMinMinutes: 30, LosslessCueMinMinutes: 12}
	opts4 := ScanOptions{ReadExternalCue: true, LossyCueMinMinutes: 30, LosslessCueMinMinutes: 20}
	if scanFingerprint(opts3) == scanFingerprint(opts4) {
		t.Fatalf("expected different fingerprint when ReadExternalCue=true and threshold changes")
	}
	if !strings.Contains(scanFingerprint(opts3), "|losslesscue=12") {
		t.Fatalf("expected losslesscue in fingerprint when ReadExternalCue=true: %q", scanFingerprint(opts3))
	}
}

func TestFindMatchingExternalCueWavFallbackRules(t *testing.T) {
	cueText := `PERFORMER "Test Artist"
TITLE "Test Album"
FILE "CDImage.wav" WAVE
  TRACK 01 AUDIO
    TITLE "Track One"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "Track Two"
    INDEX 01 03:00:00
`
	// 1. Lossless without coexisting .wav: wav fallback matches
	dir1 := t.TempDir()
	apePath := filepath.Join(dir1, "CDImage.ape")
	_ = os.WriteFile(apePath, []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir1, "CDImage.cue"), []byte(cueText), 0o644)
	if _, sheet, ok := findMatchingExternalCue(apePath, 400, true); !ok || sheet == nil || len(sheet.Tracks) != 2 {
		t.Fatalf("expected wav fallback to match CDImage.ape when CDImage.wav is absent")
	}

	// 2. Lossy mix (allowWavFallback=false): must NOT match FILE "CDImage.wav"
	if _, _, ok := findMatchingExternalCue(apePath, 400, false); ok {
		t.Fatalf("expected allowWavFallback=false to reject wav fallback")
	}

	// 3. Coexisting CDImage.wav + CDImage.flac: flac must NOT steal wav's CUE
	dir2 := t.TempDir()
	flacPath := filepath.Join(dir2, "CDImage.flac")
	wavPath := filepath.Join(dir2, "CDImage.wav")
	_ = os.WriteFile(flacPath, []byte("x"), 0o644)
	_ = os.WriteFile(wavPath, []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir2, "CDImage.cue"), []byte(cueText), 0o644)
	if _, _, ok := findMatchingExternalCue(flacPath, 400, true); ok {
		t.Fatalf("expected CDImage.flac to skip wav fallback when CDImage.wav coexists")
	}
	if _, sheet, ok := findMatchingExternalCue(wavPath, 400, true); !ok || sheet == nil {
		t.Fatalf("expected CDImage.wav itself to match CDImage.cue")
	}
}
