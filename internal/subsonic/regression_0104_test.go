package subsonic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
	"mini-subsonic/internal/scanner"
)

// N3-P2-5: Lossless source requested with same lossless format + maxBitRate should stream direct
// instead of re-encoding through ffmpeg.
func TestLosslessSameFormatWithMaxBitRateDirect(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "music")
	if err := os.MkdirAll(mediaRoot, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	flacPath := filepath.Join(mediaRoot, "track.flac")
	payload := []byte("fLaC-mock-direct-payload-0123456789")
	if err := os.WriteFile(flacPath, payload, 0o644); err != nil {
		t.Fatalf("write flac: %v", err)
	}

	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	seedTestUsers(t, store, "alice")

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Artist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID: artID, Name: "Album", ArtistName: "Artist", DirPath: mediaRoot,
	})
	songID, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: flacPath,
		Title: "Lossless Track", Artist: "Artist", Album: "Album",
		Suffix: "flac", BitRate: 950, DurationSec: 180,
		SizeBytes: int64(len(payload)), ContentType: "audio/flac",
	})
	_ = tx.Commit()

	cfg := config.Default()
	cfg.MediaRoot = mediaRoot
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.LyricsCacheDir = filepath.Join(tmp, "lyrics")
	cfg.TranscodeMode = config.TranscodeNone

	srv, err := NewServer(cfg, store, scanner.NewManager(store, mediaRoot, scanner.ScanOptions{}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/stream.view?u=alice&v=1.16.1&c=test&id=%d&format=flac&maxBitRate=128", songID), nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK direct stream, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("expected direct raw ETag, got %q", rec.Header().Get("ETag"))
	}
	if rec.Body.String() != string(payload) {
		t.Fatalf("expected exact direct bytes, got %q", rec.Body.String())
	}
}

// N3-P1-2: getAlbum and getArtist return starred & userRating via scoped Get*PrefsForIDs.
func TestGetAlbumAndGetArtistPrefsScoped(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	seedTestUsers(t, store, "alice")

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Scoped Artist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID: artID, Name: "Scoped Album", ArtistName: "Scoped Artist", DirPath: "/music/Scoped",
	})
	_, _ = db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: "/music/Scoped/01.mp3",
		Title: "One", Artist: "Scoped Artist", Album: "Scoped Album",
		Suffix: "mp3", BitRate: 320, DurationSec: 120, ContentType: "audio/mpeg",
	})
	_ = tx.Commit()

	_ = store.StarItems("alice", "artist", []int64{artID})
	_ = store.SetRating("alice", "artist", artID, 4)
	_ = store.StarItems("alice", "album", []int64{albID})
	_ = store.SetRating("alice", "album", albID, 5)

	cfg := config.Default()
	cfg.MediaRoot = "/music"
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.LyricsCacheDir = filepath.Join(tmp, "lyrics")

	srv, err := NewServer(cfg, store, scanner.NewManager(store, cfg.MediaRoot, scanner.ScanOptions{}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Check getArtist
	reqArt := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getArtist.view?u=alice&v=1.16.1&c=test&f=json&id=%d", artID), nil)
	recArt := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recArt, reqArt)
	var envArt map[string]any
	if err := json.Unmarshal(recArt.Body.Bytes(), &envArt); err != nil {
		t.Fatalf("unmarshal getArtist: %v", err)
	}
	artObj := envArt["subsonic-response"].(map[string]any)["artist"].(map[string]any)
	if artObj["starred"] == nil || artObj["starred"] == "" {
		t.Fatalf("expected artist starred, got %+v", artObj)
	}
	if int(artObj["userRating"].(float64)) != 4 {
		t.Fatalf("expected artist userRating=4, got %+v", artObj["userRating"])
	}

	// Check getAlbum
	reqAlb := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getAlbum.view?u=alice&v=1.16.1&c=test&f=json&id=%d", albID), nil)
	recAlb := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAlb, reqAlb)
	var envAlb map[string]any
	if err := json.Unmarshal(recAlb.Body.Bytes(), &envAlb); err != nil {
		t.Fatalf("unmarshal getAlbum: %v", err)
	}
	albObj := envAlb["subsonic-response"].(map[string]any)["album"].(map[string]any)
	if albObj["starred"] == nil || albObj["starred"] == "" {
		t.Fatalf("expected album starred, got %+v", albObj)
	}
	if int(albObj["userRating"].(float64)) != 5 {
		t.Fatalf("expected album userRating=5, got %+v", albObj["userRating"])
	}
}
