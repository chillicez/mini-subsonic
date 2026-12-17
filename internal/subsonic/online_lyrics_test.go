package subsonic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
)

func TestStripVersionSuffixAndInstrumental(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"秒針を噛む (Live Edit)", "秒針を噛む"},
		{"涙の誓い -Album Mix-", "涙の誓い"},
		{"雪華の神話 -in X'mas mix-", "雪華の神話"},
		{"Mercurial remembrance (LV.4 Remix)", "Mercurial remembrance"},
		{"Song Name (Acoustic Ver.) [Remastered]", "Song Name"},
		{"絆 (悲しみを越えて)", "絆 (悲しみを越えて)"},       // subtitle without version keyword: do NOT strip
		{"礼拝堂 -運命と宿命の中で-", "礼拝堂 -運命と宿命の中で-"}, // subtitle without version keyword: do NOT strip
		{"A (Live)", "A (Live)"},             // remaining stem too short (<2 runes): do NOT strip
	}
	for _, tc := range cases {
		if got := stripVersionSuffix(tc.in); got != tc.want {
			t.Errorf("stripVersionSuffix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if !isInstrumentalTitle("秒針を噛む (Instrumental)") || !isInstrumentalTitle("Test -Off Vocal-") || !isInstrumentalTitle("曲 (カラオケ)") {
		t.Errorf("expected instrumental titles to be detected")
	}
	if isInstrumentalTitle("秒針を噛む (Live Edit)") {
		t.Errorf("non-instrumental live edit should not be flagged as instrumental")
	}
}

func TestOnlineLyricsLRCLIBCacheAndFallback(t *testing.T) {
	var hits atomic.Int32
	mockLRCLIB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if ua := r.Header.Get("User-Agent"); ua == "" {
			t.Errorf("missing User-Agent header")
		}
		switch r.URL.Path {
		case "/api/get":
			if r.URL.Query().Get("track_name") == "ExactSong" {
				_ = json.NewEncoder(w).Encode(lrclibTrack{
					TrackName:    "ExactSong",
					ArtistName:   "ZUTOMAYO",
					Duration:     240,
					SyncedLyrics: "[00:01.00]Exact synced line",
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "/api/search":
			if r.URL.Query().Get("track_name") == "StrippedSong" {
				_ = json.NewEncoder(w).Encode([]lrclibTrack{
					{
						TrackName:    "StrippedSong",
						ArtistName:   "ZUTOMAYO",
						Duration:     242, // within 5s of 240s -> synced allowed
						SyncedLyrics: "[00:02.00]Fallback synced line",
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode([]lrclibTrack{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockLRCLIB.Close()

	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	lyricsDir := filepath.Join(tmp, "lyrics")
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.LyricsCacheDir = lyricsDir
	cfg.OnlineLyricsEnabled = true
	cfg.OnlineLyricsProvider = "lrclib"
	cfg.LRCLIBBaseURL = mockLRCLIB.URL

	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "ZUTOMAYO")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "TestAlb", ArtistName: "ZUTOMAYO", DirPath: tmp, SongCount: 3})
	idExact, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "1.flac"), Title: "ExactSong", Artist: "ZUTOMAYO", Album: "TestAlb", DurationSec: 240, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_exact_001"})
	idStrip, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "2.flac"), Title: "StrippedSong (Live Edit)", Artist: "ZUTOMAYO", Album: "TestAlb", DurationSec: 240, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_strip_002"})
	idMiss, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "3.flac"), Title: "NoSuchTrack", Artist: "ZUTOMAYO", Album: "TestAlb", DurationSec: 180, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_miss_003"})
	_ = tx.Commit()

	h := srv.Handler()
	fetchLyrics := func(id int64) map[string]any {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getLyricsBySongId.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", id), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out["subsonic-response"].(map[string]any)["lyricsList"].(map[string]any)
	}

	// 1. Exact hit -> cached to fp_exact_001.lrc
	ll1 := fetchLyrics(idExact)
	if len(ll1["structuredLyrics"].([]any)) != 1 {
		t.Fatalf("expected lyrics for ExactSong, got %+v", ll1)
	}
	if _, err := os.Stat(filepath.Join(lyricsDir, "fp_exact_001.lrc")); err != nil {
		t.Fatalf("expected cached .lrc file: %v", err)
	}
	hitsAfter1 := hits.Load()
	// Second request must hit disk cache (0 additional HTTP calls)
	_ = fetchLyrics(idExact)
	if hits.Load() != hitsAfter1 {
		t.Fatalf("expected cache hit without HTTP call, hits went %d -> %d", hitsAfter1, hits.Load())
	}

	// 2. Version-stripped fallback -> hits /api/search and caches fp_strip_002.lrc
	ll2 := fetchLyrics(idStrip)
	if len(ll2["structuredLyrics"].([]any)) != 1 {
		t.Fatalf("expected version-stripped lyrics for StrippedSong, got %+v", ll2)
	}
	if _, err := os.Stat(filepath.Join(lyricsDir, "fp_strip_002.lrc")); err != nil {
		t.Fatalf("expected cached .lrc file for stripped song: %v", err)
	}

	// 3. 404 -> writes .miss negative cache; second call makes 0 HTTP requests
	ll3 := fetchLyrics(idMiss)
	if ll3["structuredLyrics"] != nil {
		t.Fatalf("expected empty lyrics for NoSuchTrack, got %+v", ll3)
	}
	if _, err := os.Stat(filepath.Join(lyricsDir, "fp_miss_003.miss")); err != nil {
		t.Fatalf("expected .miss negative cache file: %v", err)
	}
	hitsAfterMiss := hits.Load()
	_ = fetchLyrics(idMiss)
	if hits.Load() != hitsAfterMiss {
		t.Fatalf("expected negative cache to block repeat HTTP call, hits went %d -> %d", hitsAfterMiss, hits.Load())
	}
}

func TestStripFeatAndMultiCandidateRanking(t *testing.T) {
	if got := stripFeatSuffix("Emotional Sphere feat. Salita"); got != "Emotional Sphere" {
		t.Errorf("stripFeatSuffix artist = %q", got)
	}
	if got := stripFeatSuffix("AAA ft. BBB"); got != "AAA" {
		t.Errorf("stripFeatSuffix ft. = %q", got)
	}
	if got := stripTitleFallback("My Song feat. Guest (Live Edit)"); got != "My Song" {
		t.Errorf("stripTitleFallback = %q", got)
	}
	if got := stripTitleFallback("My Song (feat. Guest)"); got != "My Song" {
		t.Errorf("stripTitleFallback paren feat = %q", got)
	}

	// Multiple candidates: closest synced within 5s wins
	cands := []lrclibTrack{
		{TrackName: "My Song", ArtistName: "AAA", Duration: 204, SyncedLyrics: "[00:01.00]Farther synced"},
		{TrackName: "My Song", ArtistName: "AAA", Duration: 201, SyncedLyrics: "[00:01.00]Closest synced"},
		{TrackName: "My Song", ArtistName: "AAA", Duration: 200, PlainLyrics: "Exact plain"},
	}
	if got := selectBestLRCLIBCandidate(cands, "My Song feat. BBB", "My Song", "AAA feat. BBB", "AAA", 200); got != "[00:01.00]Closest synced" {
		t.Errorf("expected closest synced lyric, got %q", got)
	}

	// All synced candidates too far (>5s): fall back to closest plain lyrics
	candsFar := []lrclibTrack{
		{TrackName: "My Song", ArtistName: "AAA", Duration: 225, SyncedLyrics: "[00:01.00]Out of sync", PlainLyrics: "Farther plain"},
		{TrackName: "My Song", ArtistName: "AAA", Duration: 215, SyncedLyrics: "[00:01.00]Also out of sync", PlainLyrics: "Closer plain"},
	}
	if got := selectBestLRCLIBCandidate(candsFar, "My Song (Live)", "My Song", "AAA feat. BBB", "AAA", 200); got != "Closer plain" {
		t.Errorf("expected closer plain lyric fallback, got %q", got)
	}
}

func TestDownloadFetchesOnlineLyricsAndCaches(t *testing.T) {
	mockLRCLIB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/get" && r.URL.Query().Get("track_name") == "RemoteTrack" {
			_ = json.NewEncoder(w).Encode(lrclibTrack{
				TrackName:    "RemoteTrack",
				ArtistName:   "RemoteArtist",
				Duration:     1,
				SyncedLyrics: "[00:00.20]Online downloaded lyric",
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockLRCLIB.Close()

	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mp3Path := filepath.Join(tmp, "remote.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo", "-t", "1", "-metadata", "title=RemoteTrack", "-metadata", "artist=RemoteArtist", mp3Path).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg gen mp3 failed: %v (%s)", err, string(out))
	}

	lyricsDir := filepath.Join(tmp, "lyrics")
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.LyricsCacheDir = lyricsDir
	cfg.OnlineLyricsEnabled = true
	cfg.OnlineLyricsProvider = "lrclib"
	cfg.LRCLIBBaseURL = mockLRCLIB.URL

	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "RemoteArtist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "RemoteAlb", ArtistName: "RemoteArtist", DirPath: tmp, SongCount: 1})
	sid, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: mp3Path,
		Title: "RemoteTrack", Artist: "RemoteArtist", Album: "RemoteAlb",
		DurationSec: 1, Suffix: "mp3", ContentType: "audio/mpeg", ContentFP: "fp_remote_dl_01",
	})
	_ = tx.Commit()

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/download.view?u=blazar&v=1.16.1&c=test&id=%d", sid), nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("download status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Verify cached in lyricsDir
	if _, err := os.Stat(filepath.Join(lyricsDir, "fp_remote_dl_01.lrc")); err != nil {
		t.Fatalf("expected online lyrics to be cached during download: %v", err)
	}

	// Verify embedded in downloaded MP3
	dlOut := filepath.Join(tmp, "downloaded.mp3")
	if err := os.WriteFile(dlOut, rec.Body.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	probeOut, err := exec.Command("ffprobe", "-v", "quiet", "-print_format", "json", "-show_format", dlOut).Output()
	if err != nil {
		t.Fatalf("ffprobe downloaded mp3: %v", err)
	}
	if !strings.Contains(string(probeOut), "Online downloaded lyric") {
		t.Fatalf("expected embedded online lyrics in downloaded MP3, got %s", string(probeOut))
	}
}
