package scanner

import (
	"testing"

	"mini-subsonic/internal/db"
)

func TestCueSheetClearsContainerMBID(t *testing.T) {
	base := db.SongRecord{
		SourcePath: "/music/Album/cd.flac",
		Suffix:     "flac",
		ContentFP:  "file-fp",
		MBID:       "container-mbid-should-not-leak",
	}
	sheet := &CueSheet{
		Title:     "Test Album",
		Performer: "Test Artist",
		Tracks: []CueTrack{
			{TrackNo: 1, Title: "Track 1", StartSec: 0, EndSec: 180, DurationSec: 180},
			{TrackNo: 2, Title: "Track 2", StartSec: 180, EndSec: 360, DurationSec: 180},
		},
	}
	probe := &ProbeResult{Tags: map[string]string{}}
	songs := cueSheetToPendingSongs(base, sheet, probe, "Album", "", "", "", 2020, "Rock", 1, false)
	if len(songs) != 2 {
		t.Fatalf("expected 2 songs, got %d", len(songs))
	}
	for i, ps := range songs {
		if ps.rec.MBID != "" {
			t.Fatalf("track %d inherited container MBID %q", i+1, ps.rec.MBID)
		}
		if ps.rec.ContentFP == "" || ps.rec.ContentFP == base.ContentFP {
			t.Fatalf("track %d expected distinct CUE ContentFP, got %q", i+1, ps.rec.ContentFP)
		}
	}
}

func TestCompatibleScanFingerprint0102Upgrade(t *testing.T) {
	optsDisabled := ScanOptions{
		EmbeddedCueFormats:    map[string]bool{"flac": true, "tak": true, "wv": true},
		ReadExternalCue:       false,
		LossyCueMinMinutes:    30,
		LosslessCueMinMinutes: 12,
	}
	current := scanFingerprint(optsDisabled)
	stored0102 := current + "|losslesscue=12"
	if !isCompatibleScanFingerprint(stored0102, current, optsDisabled) {
		t.Fatalf("expected 0.10.2 fingerprint %q to be compatible with %q when ReadExternalCue=false", stored0102, current)
	}

	optsEnabled := optsDisabled
	optsEnabled.ReadExternalCue = true
	optsEnabled.LosslessCueMinMinutes = 20
	currentEnabled := scanFingerprint(optsEnabled)
	if isCompatibleScanFingerprint(stored0102, currentEnabled, optsEnabled) {
		t.Fatalf("expected threshold change when ReadExternalCue=true NOT to be compatible")
	}
}
