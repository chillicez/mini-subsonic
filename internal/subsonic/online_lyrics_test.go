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
	"time"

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

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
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

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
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

func TestLyricaProviderTimedPlainMissAndMissingBaseURL(t *testing.T) {
	// 1. Missing or invalid LyricaBaseURL MUST disable online lyrics lookup completely.
	if p := newLyricsProvider("lyrica", "", ""); p != nil {
		t.Fatalf("expected nil provider when lyrica_base_url is empty")
	}
	if p := newLyricsProvider("lyrica", "", "not-a-url"); p != nil {
		t.Fatalf("expected nil provider when lyrica_base_url is invalid")
	}

	mockLyrica := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lyrics/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		song := r.URL.Query().Get("song")
		artist := r.URL.Query().Get("artist")
		switch {
		case song == "Lilac" && artist == "MGA":
			// Simulate netease source: data.lyrics has no timestamps, but timed_lyrics has them!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"source":        "netease",
					"hasTimestamps": true,
					"lyrics":        "Line one\nLine two",
					"timed_lyrics": []map[string]any{
						{"text": "Line one", "start_time": 1250, "end_time": 3000},
						{"text": "Line two", "start_time": 65430, "end_time": 70000},
					},
				},
			})
		case song == "BaseSong" && artist == "SoloArtist":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"source":        "lrclib",
					"hasTimestamps": false,
					"lyrics":        "Plain fallback lyrics",
				},
			})
		default:
			// Simulate Lyrica HTTP 200 empty miss
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"lyrics": "",
				},
			})
		}
	}))
	defer mockLyrica.Close()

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
	cfg.OnlineLyricsProvider = "lyrica"
	cfg.LyricaBaseURL = mockLyrica.URL

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "MGA")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Alb", ArtistName: "MGA", DirPath: tmp, SongCount: 3})
	idTimed, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "1.flac"), Title: "Lilac", Artist: "MGA", Album: "Alb", DurationSec: 200, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_lyr_1"})
	idStrip, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "2.flac"), Title: "BaseSong (Live Edit)", Artist: "SoloArtist feat. Guest", Album: "Alb", DurationSec: 200, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_lyr_2"})
	idMiss, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "3.flac"), Title: "Unknown999", Artist: "Nobody999", Album: "Alb", DurationSec: 200, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_lyr_3"})
	_ = tx.Commit()

	h := srv.Handler()
	getLyr := func(id int64) map[string]any {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getLyricsBySongId.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", id), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out["subsonic-response"].(map[string]any)["lyricsList"].(map[string]any)
	}

	// 1. Timed lyrics converted from timed_lyrics ms -> standard [mm:ss.xx] LRC and cached
	ll1 := getLyr(idTimed)
	sl1 := ll1["structuredLyrics"].([]any)[0].(map[string]any)
	if sl1["synced"] != true {
		t.Fatalf("expected synced=true from timed_lyrics, got %+v", sl1)
	}
	cachedBytes, err := os.ReadFile(filepath.Join(lyricsDir, "fp_lyr_1.lrc"))
	if err != nil || !strings.Contains(string(cachedBytes), "[00:01.25]Line one") || !strings.Contains(string(cachedBytes), "[01:05.43]Line two") {
		t.Fatalf("unexpected cached LRC from timed_lyrics: %q err=%v", string(cachedBytes), err)
	}

	// 2. Version/feat.-stripped fallback hits Stage 2 plain lyrics
	ll2 := getLyr(idStrip)
	if len(ll2["structuredLyrics"].([]any)) != 1 {
		t.Fatalf("expected stripped fallback lyrics, got %+v", ll2)
	}

	// 3. HTTP 200 empty miss -> writes .miss negative cache
	ll3 := getLyr(idMiss)
	if ll3["structuredLyrics"] != nil {
		t.Fatalf("expected empty lyrics on miss, got %+v", ll3)
	}
	if _, err := os.Stat(filepath.Join(lyricsDir, "fp_lyr_3.miss")); err != nil {
		t.Fatalf("expected .miss file on HTTP 200 empty miss: %v", err)
	}
}

func TestLyricsMissCacheMonthlyExpiryAndPermanentInstrumental(t *testing.T) {
	var hits atomic.Int32
	var returnFound atomic.Bool

	mockLyrica := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if returnFound.Load() {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"lyrics": "[00:01.00]Finally found",
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"lyrics": "",
			},
		})
	}))
	defer mockLyrica.Close()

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
	cfg.OnlineLyricsProvider = "lyrica"
	cfg.LyricaBaseURL = mockLyrica.URL

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "ArtistA")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "AlbA", ArtistName: "ArtistA", DirPath: tmp, SongCount: 2})
	idVocal, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "v.flac"), Title: "Rare Vocal Song", Artist: "ArtistA", Album: "AlbA", DurationSec: 200, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_vocal_miss"})
	idInst, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "i.flac"), Title: "Rare Vocal Song (Off Vocal)", Artist: "ArtistA", Album: "AlbA", DurationSec: 200, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_inst_miss"})
	_ = tx.Commit()

	h := srv.Handler()
	reqLyr := func(id int64) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getLyricsBySongId.view?u=admin&v=1.16.1&c=test&f=json&id=%d", id), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
	}

	// 1. Initial lookup on vocal song -> miss, creates .miss (hits=1)
	reqLyr(idVocal)
	if hits.Load() != 1 {
		t.Fatalf("expected 1 hit, got %d", hits.Load())
	}
	vocalMiss := filepath.Join(lyricsDir, "fp_vocal_miss.miss")

	// 2. Within 7 days (5 days old) -> negative cache hit, no re-search (hits stays 1)
	old5 := time.Now().Add(-5 * 24 * time.Hour)
	if err := os.Chtimes(vocalMiss, old5, old5); err != nil {
		t.Fatal(err)
	}
	reqLyr(idVocal)
	if hits.Load() != 1 {
		t.Fatalf("expected 5-day .miss to stay valid, got hits=%d", hits.Load())
	}

	// 3. Past 7 days (8 days old) -> re-searches, still missing, refreshes .miss mtime to now (hits=2)
	old8 := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(vocalMiss, old8, old8); err != nil {
		t.Fatal(err)
	}
	reqLyr(idVocal)
	if hits.Load() != 2 {
		t.Fatalf("expected expired 8-day .miss to trigger re-search, got hits=%d", hits.Load())
	}
	st, err := os.Stat(vocalMiss)
	if err != nil {
		t.Fatalf("expected refreshed .miss file: %v", err)
	}
	if time.Since(st.ModTime()) > time.Minute {
		t.Fatalf("expected .miss mtime refreshed to now, got %v", st.ModTime())
	}

	// 4. Past 7 days again, now lyrics exist -> writes .lrc and removes .miss (hits=3)
	returnFound.Store(true)
	if err := os.Chtimes(vocalMiss, old8, old8); err != nil {
		t.Fatal(err)
	}
	reqLyr(idVocal)
	if hits.Load() != 3 {
		t.Fatalf("expected hits=3, got %d", hits.Load())
	}
	if _, err := os.Stat(filepath.Join(lyricsDir, "fp_vocal_miss.lrc")); err != nil {
		t.Fatalf("expected .lrc created after re-search hit: %v", err)
	}
	if _, err := os.Stat(vocalMiss); !os.IsNotExist(err) {
		t.Fatalf("expected .miss removed after .lrc cached, err=%v", err)
	}

	// 5. Instrumental track -> creates .miss without hitting provider, and even at 60 days old never re-searches
	reqLyr(idInst)
	instMiss := filepath.Join(lyricsDir, "fp_inst_miss.miss")
	old60 := time.Now().Add(-60 * 24 * time.Hour)
	if err := os.Chtimes(instMiss, old60, old60); err != nil {
		t.Fatal(err)
	}
	reqLyr(idInst)
	if hits.Load() != 3 {
		t.Fatalf("expected instrumental .miss to be permanent without provider call, got hits=%d", hits.Load())
	}
}

func TestPlainLyricsCache15DayUpgradeWithSimilarityCheck(t *testing.T) {
	var hits atomic.Int32
	var mode atomic.Int32 // 0=mismatch synced, 1=matching synced

	plainCached := "夜空に咲いた星を見上げて\n君の名前を呼んでいる\n変わらない想いを胸に抱いて\n明日へ歩いていく"
	mismatchSynced := "[00:01.00]Completely unrelated English pop song lyrics\n[00:05.00]Nothing in common with the cached Japanese track"
	matchingSynced := "[00:01.20]夜空に咲いた星を見上げて\n[00:05.40]君の名前を呼んでいる！\n[00:10.10]変わらない想いを胸に抱いて\n[00:15.00]明日へ歩いていく"

	mockLyrica := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lyr := mismatchSynced
		if mode.Load() == 1 {
			lyr = matchingSynced
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"lyrics": lyr,
			},
		})
	}))
	defer mockLyrica.Close()

	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	lyricsDir := filepath.Join(tmp, "lyrics")
	if err := os.MkdirAll(lyricsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.LyricsCacheDir = lyricsDir
	cfg.OnlineLyricsEnabled = true
	cfg.OnlineLyricsProvider = "lyrica"
	cfg.LyricaBaseURL = mockLyrica.URL

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "ArtistB")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "AlbB", ArtistName: "ArtistB", DirPath: tmp, SongCount: 1})
	sid, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "s.flac"),
		Title: "Starry Night", Artist: "ArtistB", Album: "AlbB",
		DurationSec: 210, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_plain_upgrade",
	})
	_ = tx.Commit()

	lrcPath := filepath.Join(lyricsDir, "fp_plain_upgrade.lrc")
	if err := os.WriteFile(lrcPath, []byte(plainCached), 0o644); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()
	getSyncedFlag := func() bool {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getLyricsBySongId.view?u=admin&v=1.16.1&c=test&f=json&id=%d", sid), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		ll := out["subsonic-response"].(map[string]any)["lyricsList"].(map[string]any)
		sl := ll["structuredLyrics"].([]any)[0].(map[string]any)
		return sl["synced"] == true
	}

	// 1. Plain cache 5 days old (< 7 days) -> no refresh (hits=0)
	old5 := time.Now().Add(-5 * 24 * time.Hour)
	_ = os.Chtimes(lrcPath, old5, old5)
	if getSyncedFlag() {
		t.Fatalf("expected unsynced cached lyrics")
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 provider hits for 5-day plain cache, got %d", hits.Load())
	}

	// 2. Plain cache 8 days old, provider returns mismatched synced lyrics -> rejected, keeps plain, mtime refreshed (hits=1)
	old8 := time.Now().Add(-8 * 24 * time.Hour)
	_ = os.Chtimes(lrcPath, old8, old8)
	mode.Store(0)
	if getSyncedFlag() {
		t.Fatalf("expected mismatched synced lyrics to be rejected and keep plain")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 hit, got %d", hits.Load())
	}
	st, _ := os.Stat(lrcPath)
	if time.Since(st.ModTime()) > time.Minute {
		t.Fatalf("expected mtime bumped after rejected upgrade, got %v", st.ModTime())
	}
	// Immediate follow-up does not re-query because mtime was bumped
	_ = getSyncedFlag()
	if hits.Load() != 1 {
		t.Fatalf("expected no immediate re-query after bumped mtime, got hits=%d", hits.Load())
	}

	// 3. Plain cache 8 days old again, provider returns matching synced lyrics -> upgraded! (hits=2)
	_ = os.Chtimes(lrcPath, old8, old8)
	mode.Store(1)
	if !getSyncedFlag() {
		t.Fatalf("expected matching synced lyrics to replace plain cache")
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits, got %d", hits.Load())
	}
	gotDisk, _ := os.ReadFile(lrcPath)
	if !strings.Contains(string(gotDisk), "[00:01.20]") {
		t.Fatalf("expected synced LRC written to disk, got %q", string(gotDisk))
	}

	// 4. Now cached file is synced LRC -> 60 days (< 90 days) does NOT trigger refresh (hits stays 2)
	old60 := time.Now().Add(-60 * 24 * time.Hour)
	_ = os.Chtimes(lrcPath, old60, old60)
	if !getSyncedFlag() {
		t.Fatalf("expected synced lyrics to remain synced")
	}
	if hits.Load() != 2 {
		t.Fatalf("expected synced cache within 90 days not to trigger refresh, got hits=%d", hits.Load())
	}
}

func TestSyncedLyricsCache90DayRefreshComparison(t *testing.T) {
	var hits atomic.Int32
	var mode atomic.Int32 // 0=plain downgrade, 1=coarse worse synced, 2=higher quality synced

	// Existing cached synced LRC: coarse integer timestamps, stops early at 00:40 of a 210s song.
	oldCoarseSynced := "[00:05.00]夜空に咲いた星を見上げて\n[00:15.00]君の名前を呼んでいる\n[00:25.00]変わらない想いを胸に抱いて\n[00:40.00]明日へ歩いていく"
	plainOnly := "夜空に咲いた星を見上げて\n君の名前を呼んでいる"
	// Worse synced: overshoots song duration (04:30 > 210s + 10s).
	overshootSynced := "[00:05.00]夜空に咲いた星を見上げて\n[00:15.00]君の名前を呼んでいる\n[00:25.00]変わらない想いを胸に抱いて\n[04:30.00]明日へ歩いていく"
	// Better synced: same song text, sub-second precision, full song coverage up to 03:15.
	betterSynced := "[00:05.23]夜空に咲いた星を見上げて\n[01:05.45]君の名前を呼んでいる\n[02:10.67]変わらない想いを胸に抱いて\n[03:15.89]明日へ歩いていく"

	mockLyrica := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lyr := plainOnly
		switch mode.Load() {
		case 1:
			lyr = overshootSynced
		case 2:
			lyr = betterSynced
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"lyrics": lyr,
			},
		})
	}))
	defer mockLyrica.Close()

	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	lyricsDir := filepath.Join(tmp, "lyrics")
	if err := os.MkdirAll(lyricsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.LyricsCacheDir = lyricsDir
	cfg.OnlineLyricsEnabled = true
	cfg.OnlineLyricsProvider = "lyrica"
	cfg.LyricaBaseURL = mockLyrica.URL

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "ArtistC")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "AlbC", ArtistName: "ArtistC", DirPath: tmp, SongCount: 1})
	sid, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: filepath.Join(tmp, "c.flac"),
		Title: "Starry Sky", Artist: "ArtistC", Album: "AlbC",
		DurationSec: 210, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_synced_90d",
	})
	_ = tx.Commit()

	lrcPath := filepath.Join(lyricsDir, "fp_synced_90d.lrc")
	if err := os.WriteFile(lrcPath, []byte(oldCoarseSynced), 0o644); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()
	reqLyr := func() {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getLyricsBySongId.view?u=admin&v=1.16.1&c=test&f=json&id=%d", sid), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
	}

	old95 := time.Now().Add(-95 * 24 * time.Hour)

	// 1. 95 days old, provider returns plain only -> must NOT downgrade, keeps old synced, bumps mtime (hits=1)
	_ = os.Chtimes(lrcPath, old95, old95)
	mode.Store(0)
	reqLyr()
	if hits.Load() != 1 {
		t.Fatalf("expected 1 hit, got %d", hits.Load())
	}
	disk1, _ := os.ReadFile(lrcPath)
	if string(disk1) != oldCoarseSynced {
		t.Fatalf("expected plain downgrade rejected, disk=%q", string(disk1))
	}

	// 2. 95 days old, provider returns duration-overshooting synced LRC -> rejected, keeps old synced (hits=2)
	_ = os.Chtimes(lrcPath, old95, old95)
	mode.Store(1)
	reqLyr()
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits, got %d", hits.Load())
	}
	disk2, _ := os.ReadFile(lrcPath)
	if string(disk2) != oldCoarseSynced {
		t.Fatalf("expected overshooting synced LRC rejected, disk=%q", string(disk2))
	}

	// 3. 95 days old, provider returns higher-quality synced LRC (sub-second precision + full coverage) -> upgraded! (hits=3)
	_ = os.Chtimes(lrcPath, old95, old95)
	mode.Store(2)
	reqLyr()
	if hits.Load() != 3 {
		t.Fatalf("expected 3 hits, got %d", hits.Load())
	}
	disk3, _ := os.ReadFile(lrcPath)
	if !strings.Contains(string(disk3), "[03:15.89]") {
		t.Fatalf("expected upgraded synced LRC on disk, got %q", string(disk3))
	}
}
