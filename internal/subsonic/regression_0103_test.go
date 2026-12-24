package subsonic

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
	"mini-subsonic/internal/scanner"
)

func TestSelectStreamProfileMaxBitRateWithoutFormat(t *testing.T) {
	mp3High := &db.SongRecord{Suffix: "mp3", BitRate: 320, ContentType: "audio/mpeg"}
	_, args, _ := selectStreamProfile(mp3High, "", 128)
	if isStreamCopyArgs(args) {
		t.Fatalf("expected downscale transcode for 320k mp3 with maxBitRate=128, got stream copy: %v", args)
	}

	_, argsCopy, _ := selectStreamProfile(mp3High, "", 0)
	if !isStreamCopyArgs(argsCopy) {
		t.Fatalf("expected stream copy for 320k mp3 with maxBitRate=0, got: %v", argsCopy)
	}

	_, argsNoDown, _ := selectStreamProfile(mp3High, "", 320)
	if !isStreamCopyArgs(argsNoDown) {
		t.Fatalf("expected stream copy for 320k mp3 with maxBitRate=320, got: %v", argsNoDown)
	}
}

func TestIsDisallowedLossyTargetSameSuffix(t *testing.T) {
	// mpc_format="mpc" => forceCompatTranscode=false => format=mpc allowed
	if isDisallowedLossyTarget("mpc", "mpc", false) {
		t.Fatalf("expected format=mpc to be allowed for .mpc when forceCompatTranscode=false")
	}
	// mpc_format="opus" => forceCompatTranscode=true => format=mpc disallowed
	if !isDisallowedLossyTarget("mpc", "mpc", true) {
		t.Fatalf("expected format=mpc to be disallowed for .mpc when forceCompatTranscode=true")
	}
	// Lossy source requesting flac is always disallowed
	if !isDisallowedLossyTarget("flac", "mp3", false) {
		t.Fatalf("expected format=flac to be disallowed for .mp3")
	}
}

func TestToChildModeAllLowBitrateLossyCue(t *testing.T) {
	cfg := config.Default()
	cfg.TranscodeMode = config.TranscodeAll
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeLossyMinBitRate = 256
	srv, err := NewServer(cfg, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	lowCue := db.SongRecord{
		ID:          1,
		Title:       "Low Bitrate Mix Track",
		Suffix:      "m4a",
		BitRate:     192,
		ContentType: "audio/mp4",
		IsCueTrack:  true,
	}
	cLow := srv.toChild(lowCue, "alice", false)
	if cLow.TranscodedSuffix != "m4a" || cLow.TranscodedContentType != "audio/mp4" {
		t.Fatalf("expected low-bitrate lossy CUE under mode=all to stream-copy m4a, got suffix=%q ct=%q",
			cLow.TranscodedSuffix, cLow.TranscodedContentType)
	}

	highCue := db.SongRecord{
		ID:          2,
		Title:       "High Bitrate Mix Track",
		Suffix:      "m4a",
		BitRate:     320,
		ContentType: "audio/mp4",
		IsCueTrack:  true,
	}
	cHigh := srv.toChild(highCue, "alice", false)
	if cHigh.TranscodedSuffix != "opus" || cHigh.TranscodedContentType != "audio/ogg" {
		t.Fatalf("expected high-bitrate lossy CUE under mode=all to transcode to opus, got suffix=%q ct=%q",
			cHigh.TranscodedSuffix, cHigh.TranscodedContentType)
	}
}

func TestProbeCacheSingleflightCancelPanicAndIsolation(t *testing.T) {
	tmp := t.TempDir()
	f := filepath.Join(tmp, "sample.flac")
	if err := os.WriteFile(f, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := newProbeCache()
	var calls atomic.Int32
	gate := make(chan struct{})
	pc.probeFn = func(ctx context.Context, path string) (*scanner.ProbeResult, error) {
		calls.Add(1)
		<-gate
		return &scanner.ProbeResult{
			Suffix: "flac",
			Tags:   map[string]string{"title": "Original"},
		}, nil
	}

	// Start leader
	leaderDone := make(chan *scanner.ProbeResult, 1)
	go func() {
		res, err := pc.ProbeFile(context.Background(), f)
		if err != nil {
			t.Errorf("leader probe failed: %v", err)
		}
		leaderDone <- res
	}()

	// Wait briefly so leader registers flight
	time.Sleep(20 * time.Millisecond)

	// Start a waiter with short timeout — must return context.DeadlineExceeded promptly
	cancelCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := pc.ProbeFile(cancelCtx, f); err == nil {
		t.Fatalf("expected waiter to return context error")
	}

	// Unblock leader
	close(gate)
	res1 := <-leaderDone
	if res1 == nil || res1.Tags["title"] != "Original" {
		t.Fatalf("unexpected leader result: %+v", res1)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected singleflight 1 call, got %d", calls.Load())
	}

	// Mutating returned Tags must not corrupt cached entry
	res1.Tags["title"] = "Mutated"
	res2, err := pc.ProbeFile(context.Background(), f)
	if err != nil || res2 == nil || res2.Tags["title"] != "Original" {
		t.Fatalf("expected isolated cached Tags, got %+v (err=%v)", res2, err)
	}

	// Panic recovery
	f2 := filepath.Join(tmp, "panic.flac")
	_ = os.WriteFile(f2, []byte("dummy2"), 0o644)
	pc.probeFn = func(ctx context.Context, path string) (*scanner.ProbeResult, error) {
		panic("boom")
	}
	_, err = pc.ProbeFile(context.Background(), f2)
	if err == nil || !strings.Contains(err.Error(), "probe panic") {
		t.Fatalf("expected recovered panic error, got %v", err)
	}
}
