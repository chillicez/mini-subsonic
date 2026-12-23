package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
	"mini-subsonic/internal/scanner"
)

func setupTestServer(t *testing.T) *Server {
	t.Helper()
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	artID, _ := db.UpsertArtist(tx, "TestArtist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID: artID, Name: "TestAlbum", ArtistName: "TestArtist",
		DirPath: "/music/TestAlbum", Year: 2024, Genre: "Rock",
		CoverSourceType: "external", CoverSourcePath: "/music/TestAlbum/cover.jpg",
	})
	songID, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: "/music/TestAlbum/01.flac",
		TrackNo: 1, DiscNo: 1, Title: "Track One", Artist: "TestArtist", Album: "TestAlbum",
		Year: 2024, Genre: "Rock", DurationSec: 210, Suffix: "flac", ContentType: "audio/flac", BitRate: 1000,
	})
	_, _ = db.PruneAndRecompute(tx, map[int64]struct{}{songID: {}})
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	cfg := config.Default()
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	mgr := scanner.NewManager(store, "/music", scanner.ScanOptions{})
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, mgr)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestAndroidAndSymfoniumEndpoints(t *testing.T) {
	srv := setupTestServer(t)
	h := srv.Handler()

	endpoints := []string{
		"/rest/ping.view?u=blazar&v=1.16.1&c=Symfonium",
		"/rest/getUser.view?u=blazar&v=1.16.1&c=Symfonium&username=blazar",
		"/rest/getGenres.view?u=blazar&v=1.16.1&c=SubsonicPlayer",
		"/rest/getAlbumList.view?u=blazar&v=1.16.1&c=SubsonicPlayer&type=alphabeticalByName&size=20",
		"/rest/getAlbumList2.view?u=blazar&v=1.16.1&c=Symfonium&type=alphabeticalByName&size=500&offset=0",
		"/rest/getIndexes.view?u=blazar&v=1.16.1&c=SubsonicPlayer",
		"/rest/getMusicDirectory.view?u=blazar&v=1.16.1&c=SubsonicPlayer&id=ar-1",
		"/rest/getMusicDirectory.view?u=blazar&v=1.16.1&c=SubsonicPlayer&id=al-1",
		"/rest/getSongsByGenre.view?u=blazar&v=1.16.1&c=SubsonicPlayer&genre=Rock",
		"/rest/getRandomSongs.view?u=blazar&v=1.16.1&c=SubsonicPlayer&size=5",
		"/rest/getPlaylists.view?u=blazar&v=1.16.1&c=Symfonium",
		"/rest/getStarred.view?u=blazar&v=1.16.1&c=Symfonium",
		"/rest/getStarred2.view?u=blazar&v=1.16.1&c=Symfonium",
		"/rest/scrobble.view?u=blazar&v=1.16.1&c=Symfonium&id=1",
		"/rest/getInternetRadioStations.view?u=blazar&v=1.16.1&c=Symfonium",
		"/rest/getBookmarks.view?u=blazar&v=1.16.1&c=Symfonium",
		"/rest/getPlayQueue.view?u=blazar&v=1.16.1&c=SubsonicPlayer",
		"/rest/savePlayQueue.view?u=blazar&v=1.16.1&c=SubsonicPlayer&id=1",
		"/rest/getLyrics?u=blazar&v=1.16.1&c=Tempus&artist=TestArtist&title=Track+One",
		"/rest/getLyricsBySongId?u=blazar&v=1.16.1&c=Tempus&id=1",
		"/rest/getArtistInfo2.view?u=blazar&v=1.16.1&c=Symfonium&id=1",
		"/rest/getAlbumInfo2.view?u=blazar&v=1.16.1&c=Symfonium&id=1",
		"/rest/search3.view?u=blazar&v=1.16.1&c=Symfonium&query=&artistCount=500&albumCount=500&songCount=500",
	}

	for _, ep := range endpoints {
		// Verify JSON response
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ep+"&f=json", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("JSON %s: status=%d body=%s", ep, rec.Code, rec.Body.String())
		}
		var env map[string]map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("JSON %s invalid json: %v body=%s", ep, err, rec.Body.String())
		}
		if env["subsonic-response"]["status"] != "ok" {
			t.Fatalf("JSON %s not ok: %s", ep, rec.Body.String())
		}

		// Verify XML response
		recXML := httptest.NewRecorder()
		h.ServeHTTP(recXML, httptest.NewRequest(http.MethodGet, ep, nil))
		if recXML.Code != http.StatusOK {
			t.Fatalf("XML %s: status=%d", ep, recXML.Code)
		}
		var resp Response
		if err := xml.Unmarshal(recXML.Body.Bytes(), &resp); err != nil {
			t.Fatalf("XML %s invalid xml: %v body=%s", ep, err, recXML.Body.String())
		}
		if resp.Status != "ok" {
			t.Fatalf("XML %s not ok: %s", ep, recXML.Body.String())
		}
	}

	// Spot-check getGenres returns Rock with songCount=1, albumCount=1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/rest/getGenres?u=blazar&v=1.16.1&c=t&f=json", nil))
	var gEnv struct {
		R struct {
			Genres struct {
				Genre []Genre `json:"genre"`
			} `json:"genres"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gEnv); err != nil {
		t.Fatalf("unmarshal getGenres: %v", err)
	}
	if len(gEnv.R.Genres.Genre) != 1 || gEnv.R.Genres.Genre[0].Value != "Rock" || gEnv.R.Genres.Genre[0].SongCount != 1 {
		t.Fatalf("unexpected getGenres: %+v", gEnv.R.Genres.Genre)
	}
}

func TestLyricsLookupAndParsing(t *testing.T) {
	tmp := t.TempDir()
	musicDir := filepath.Join(tmp, "AlbumDir")
	_ = os.MkdirAll(musicDir, 0o755)
	audioPath := filepath.Join(musicDir, "CDImage.tak")
	_ = os.WriteFile(audioPath, []byte("dummy"), 0o644)
	lrcPath := filepath.Join(musicDir, "Track One.lrc")
	_ = os.WriteFile(lrcPath, []byte("[ti:Track One]\r\n[00:04.98]Hello world\r\n[00:10.50]Second line\r\n"), 0o644)

	store, err := db.Open(filepath.Join(tmp, "lyrics.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "TestArtist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Alb", ArtistName: "TestArtist", DirPath: musicDir})
	song1, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: audioPath, CueIndex: 1, TrackNo: 1, IsCueTrack: true,
		Title: "Track One", Artist: "TestArtist", Album: "Alb", Suffix: "tak", ContentType: "audio/x-tak",
	})
	song2, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: audioPath, CueIndex: 2, TrackNo: 2, IsCueTrack: true,
		Title: "No Lyrics Track", Artist: "TestArtist", Album: "Alb", Suffix: "tak", ContentType: "audio/x-tak",
	})
	_, _ = db.PruneAndRecompute(tx, map[int64]struct{}{song1: {}, song2: {}})
	_ = tx.Commit()

	cfg := config.Default()
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, scanner.NewManager(store, tmp, scanner.ScanOptions{}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	h := srv.Handler()

	// 1. getLyrics finds Track One.lrc
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/rest/getLyrics?u=blazar&v=1.16.1&c=Tempus&artist=TestArtist&title=Track+One&f=json", nil))
	if !strings.Contains(rec.Body.String(), "Hello world") {
		t.Fatalf("getLyrics expected LRC content, got: %s", rec.Body.String())
	}

	// 2. getLyricsBySongId returns synced structuredLyrics with start=4980
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId?u=blazar&v=1.16.1&c=Tempus&id=1&f=json", nil))
	if !strings.Contains(rec2.Body.String(), `"synced":true`) || !strings.Contains(rec2.Body.String(), `"start":4980`) {
		t.Fatalf("getLyricsBySongId expected synced LRC, got: %s", rec2.Body.String())
	}

	// 3. Song without .lrc or LYRICS tag returns empty lyricsList
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId?u=blazar&v=1.16.1&c=Tempus&id=2&f=json", nil))
	if strings.Contains(rec3.Body.String(), "structuredLyrics") {
		t.Fatalf("expected empty lyricsList for song without lyrics, got: %s", rec3.Body.String())
	}
}

func TestBookmarksLifecycle(t *testing.T) {
	srv := setupTestServer(t)
	h := srv.Handler()

	// 1. Create bookmark
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/rest/createBookmark.view?u=blazar&v=1.16.1&c=Symfonium&id=1&position=45200&comment=resume&f=json", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("createBookmark failed: %s", rec.Body.String())
	}

	// 2. Get bookmarks (JSON & XML)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/rest/getBookmarks.view?u=blazar&v=1.16.1&c=Symfonium&f=json", nil))
	if !strings.Contains(rec2.Body.String(), `"position":45200`) || !strings.Contains(rec2.Body.String(), `"Track One"`) {
		t.Fatalf("getBookmarks JSON missing entry: %s", rec2.Body.String())
	}
	recXML := httptest.NewRecorder()
	h.ServeHTTP(recXML, httptest.NewRequest(http.MethodGet, "/rest/getBookmarks.view?u=blazar&v=1.16.1&c=Symfonium", nil))
	if !strings.Contains(recXML.Body.String(), `position="45200"`) {
		t.Fatalf("getBookmarks XML missing position: %s", recXML.Body.String())
	}

	// 3. Update bookmark position
	recUpd := httptest.NewRecorder()
	h.ServeHTTP(recUpd, httptest.NewRequest(http.MethodGet, "/rest/createBookmark.view?u=blazar&v=1.16.1&c=Symfonium&id=1&position=90000&f=json", nil))
	if !strings.Contains(recUpd.Body.String(), `"status":"ok"`) {
		t.Fatalf("update bookmark failed: %s", recUpd.Body.String())
	}
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/rest/getBookmarks.view?u=blazar&v=1.16.1&c=Symfonium&f=json", nil))
	if !strings.Contains(rec3.Body.String(), `"position":90000`) {
		t.Fatalf("updated position not reflected: %s", rec3.Body.String())
	}

	// 4. Delete bookmark
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, httptest.NewRequest(http.MethodGet, "/rest/deleteBookmark.view?u=blazar&v=1.16.1&c=Symfonium&id=1&f=json", nil))
	if !strings.Contains(recDel.Body.String(), `"status":"ok"`) {
		t.Fatalf("deleteBookmark failed: %s", recDel.Body.String())
	}
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, httptest.NewRequest(http.MethodGet, "/rest/getBookmarks.view?u=blazar&v=1.16.1&c=Symfonium&f=json", nil))
	if strings.Contains(rec4.Body.String(), `"Track One"`) {
		t.Fatalf("deleted bookmark still returned: %s", rec4.Body.String())
	}
}

func TestDownloadDirectAndCueHeaders(t *testing.T) {
	srv := setupTestServer(t)
	store := srv.store
	tmp := t.TempDir()

	// 1. Create a real dummy single-track file
	singlePath := filepath.Join(tmp, "01 - Hello.flac")
	rawBytes := []byte("fLaC-dummy-original-content")
	if err := os.WriteFile(singlePath, rawBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	cueLosslessPath := filepath.Join(tmp, "disc.tak")
	if err := os.WriteFile(cueLosslessPath, []byte("tak-dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	cueLossyPath := filepath.Join(tmp, "mix.mp3")
	if err := os.WriteFile(cueLossyPath, []byte("mp3-dummy"), 0o644); err != nil {
		t.Fatal(err)
	}

	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	artID, err := db.UpsertArtist(tx, "Test Artist")
	if err != nil {
		t.Fatal(err)
	}
	albID, err := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID:   artID,
		Name:       "Test Album",
		ArtistName: "Test Artist",
		DirPath:    tmp,
	})
	if err != nil {
		t.Fatal(err)
	}
	singleID, err := db.UpsertSong(tx, db.SongRecord{
		AlbumID:     albID,
		ArtistID:    artID,
		SourcePath:  singlePath,
		TrackNo:     1,
		DiscNo:      1,
		Title:       "Hello",
		Artist:      "Test Artist",
		Album:       "Test Album",
		DurationSec: 120,
		Suffix:      "flac",
		ContentType: "audio/flac",
		IsCueTrack:  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	cueLosslessID, err := db.UpsertSong(tx, db.SongRecord{
		AlbumID:     albID,
		ArtistID:    artID,
		SourcePath:  cueLosslessPath,
		CueIndex:    2,
		TrackNo:     2,
		DiscNo:      1,
		Title:       "Lossless Track",
		Artist:      "Test Artist",
		Album:       "Test Album",
		StartSec:    10,
		DurationSec: 30,
		Suffix:      "tak",
		ContentType: "audio/x-tak",
		IsCueTrack:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cueLossyID, err := db.UpsertSong(tx, db.SongRecord{
		AlbumID:     albID,
		ArtistID:    artID,
		SourcePath:  cueLossyPath,
		CueIndex:    3,
		TrackNo:     3,
		DiscNo:      1,
		Title:       "Mix Track",
		Artist:      "DJ",
		Album:       "Mix Album",
		StartSec:    60,
		DurationSec: 120,
		Suffix:      "mp3",
		ContentType: "audio/mpeg",
		IsCueTrack:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()

	// Direct download
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/download.view?u=admin&v=1.16.1&c=test&id=%d", singleID), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("direct download status=%d body=%s", rec.Code, rec.Body.String())
	}
	if string(rec.Body.Bytes()) != string(rawBytes) {
		t.Fatalf("direct download body mismatch: got %q", rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "01 - Hello.flac") {
		t.Fatalf("unexpected direct Content-Disposition: %q", cd)
	}

	// HEAD lossless CUE download -> FLAC
	req2 := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/rest/download.view?u=admin&v=1.16.1&c=test&id=%d", cueLosslessID), nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("lossless CUE HEAD status=%d", rec2.Code)
	}
	if ct := rec2.Header().Get("Content-Type"); ct != "audio/flac" {
		t.Fatalf("expected audio/flac, got %q", ct)
	}
	if cd := rec2.Header().Get("Content-Disposition"); !strings.Contains(cd, "02 - Lossless Track.flac") {
		t.Fatalf("unexpected lossless CUE Content-Disposition: %q", cd)
	}

	// HEAD lossy CUE download -> MP3 copy
	req3 := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/rest/download.view?u=admin&v=1.16.1&c=test&id=%d", cueLossyID), nil)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("lossy CUE HEAD status=%d", rec3.Code)
	}
	if ct := rec3.Header().Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("expected audio/mpeg, got %q", ct)
	}
	if cd := rec3.Header().Get("Content-Disposition"); !strings.Contains(cd, "03 - Mix Track.mp3") {
		t.Fatalf("unexpected lossy CUE Content-Disposition: %q", cd)
	}
}

func TestStarUnstarAndSetRatingLifecycle(t *testing.T) {
	srv := setupTestServer(t)
	store := srv.store

	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	artID, err := db.UpsertArtist(tx, "Star Artist")
	if err != nil {
		t.Fatal(err)
	}
	albID, err := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID:   artID,
		Name:       "Star Album",
		ArtistName: "Star Artist",
		DirPath:    "/music/star",
		SongCount:  1,
	})
	if err != nil {
		t.Fatal(err)
	}
	songID, err := db.UpsertSong(tx, db.SongRecord{
		AlbumID:     albID,
		ArtistID:    artID,
		SourcePath:  "/music/star/01.flac",
		TrackNo:     1,
		DiscNo:      1,
		Title:       "Star Track",
		Artist:      "Star Artist",
		Album:       "Star Album",
		DurationSec: 200,
		Suffix:      "flac",
		ContentType: "audio/flac",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()
	doJSON := func(path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s -> status %d body=%s", path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		sub := out["subsonic-response"].(map[string]any)
		if sub["status"] != "ok" {
			t.Fatalf("%s -> status=%v body=%s", path, sub["status"], rec.Body.String())
		}
		return sub
	}

	// 1. Star song, album, and artist in one request
	doJSON(fmt.Sprintf("/rest/star.view?u=alice&v=1.16.1&c=test&f=json&id=%d&albumId=%d&artistId=%d", songID, albID, artID))

	// 2. Set rating 4 on song, 5 on album (al-<id>)
	doJSON(fmt.Sprintf("/rest/setRating.view?u=alice&v=1.16.1&c=test&f=json&id=%d&rating=4", songID))
	doJSON(fmt.Sprintf("/rest/setRating.view?u=alice&v=1.16.1&c=test&f=json&id=al-%d&rating=5", albID))

	// 3. Verify getSong reflects starred + userRating=4
	songResp := doJSON(fmt.Sprintf("/rest/getSong.view?u=alice&v=1.16.1&c=test&f=json&id=%d", songID))
	sg := songResp["song"].(map[string]any)
	if sg["starred"] == nil || sg["starred"] == "" {
		t.Fatalf("expected song to be starred, got %+v", sg)
	}
	if int(sg["userRating"].(float64)) != 4 {
		t.Fatalf("expected song userRating=4, got %v", sg["userRating"])
	}

	// 4. Verify getAlbum reflects starred + userRating=5
	albResp := doJSON(fmt.Sprintf("/rest/getAlbum.view?u=alice&v=1.16.1&c=test&f=json&id=%d", albID))
	al := albResp["album"].(map[string]any)
	if al["starred"] == nil || al["starred"] == "" {
		t.Fatalf("expected album to be starred, got %+v", al)
	}
	if int(al["userRating"].(float64)) != 5 {
		t.Fatalf("expected album userRating=5, got %v", al["userRating"])
	}

	// 5. Verify getStarred2 returns artist, album, and song
	st2 := doJSON("/rest/getStarred2.view?u=alice&v=1.16.1&c=test&f=json")["starred2"].(map[string]any)
	if len(st2["artist"].([]any)) != 1 || len(st2["album"].([]any)) != 1 || len(st2["song"].([]any)) != 1 {
		t.Fatalf("expected 1 starred artist/album/song, got %+v", st2)
	}

	// 6. Verify getAlbumList2?type=starred returns the starred album
	al2 := doJSON("/rest/getAlbumList2.view?u=alice&v=1.16.1&c=test&f=json&type=starred")["albumList2"].(map[string]any)
	if len(al2["album"].([]any)) != 1 {
		t.Fatalf("expected 1 starred album in albumList2, got %+v", al2)
	}

	// 7. Clear song rating (rating=0) and unstar all
	doJSON(fmt.Sprintf("/rest/setRating.view?u=alice&v=1.16.1&c=test&f=json&id=%d&rating=0", songID))
	doJSON(fmt.Sprintf("/rest/unstar.view?u=alice&v=1.16.1&c=test&f=json&id=%d&albumId=%d&artistId=%d", songID, albID, artID))

	songResp2 := doJSON(fmt.Sprintf("/rest/getSong.view?u=alice&v=1.16.1&c=test&f=json&id=%d", songID))
	sg2 := songResp2["song"].(map[string]any)
	if _, has := sg2["starred"]; has {
		t.Fatalf("expected song starred to be cleared, got %+v", sg2)
	}
	if _, has := sg2["userRating"]; has {
		t.Fatalf("expected song userRating to be cleared, got %+v", sg2)
	}

	st2After := doJSON("/rest/getStarred2.view?u=alice&v=1.16.1&c=test&f=json")["starred2"].(map[string]any)
	if st2After["song"] != nil || st2After["album"] != nil || st2After["artist"] != nil {
		t.Fatalf("expected empty starred2 after unstar, got %+v", st2After)
	}
}

func TestUserDBSurvivesLibraryRebuildAndPathMove(t *testing.T) {
	tmp := t.TempDir()
	libPath := filepath.Join(tmp, "library.db")
	userPath := filepath.Join(tmp, "user.db")

	newSrv := func() (*Server, *db.Store) {
		store, err := db.OpenWithUserDB(libPath, userPath)
		if err != nil {
			t.Fatalf("OpenWithUserDB: %v", err)
		}
		cfg := config.Default()
		cfg.DBPath = libPath
		cfg.UserDBPath = userPath
		cfg.MediaRoot = tmp
		cfg.CoverCacheDir = filepath.Join(tmp, "covers")
		seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
		srv, err := NewServer(cfg, store, nil)
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		return srv, store
	}

	// Phase 1: Initial library.db with song at /music/old_dir/old_name.flac
	srv1, store1 := newSrv()
	tx, _ := store1.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Yuki Kajiura")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID: artID, Name: "Fiction", ArtistName: "Yuki Kajiura", DirPath: "/music/old_dir", Year: 2003, SongCount: 1,
	})
	songID1, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: "/music/old_dir/old_name.flac",
		TrackNo: 1, DiscNo: 1, Title: "Key of the Twilight", Artist: "Yuki Kajiura", Album: "Fiction", Year: 2003,
		DurationSec: 225, Suffix: "flac", ContentType: "audio/flac",
	})
	_ = tx.Commit()

	doOK := func(h http.Handler, path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s -> status %d", path, rec.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return out["subsonic-response"].(map[string]any)
	}

	h1 := srv1.Handler()
	doOK(h1, fmt.Sprintf("/rest/star.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&albumId=%d&artistId=%d", songID1, albID, artID))
	doOK(h1, fmt.Sprintf("/rest/setRating.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&rating=5", songID1))
	doOK(h1, fmt.Sprintf("/rest/createBookmark.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&position=42000&comment=fav", songID1))
	// Scrobble twice (submission=true) + once now-playing (submission=false)
	doOK(h1, fmt.Sprintf("/rest/scrobble.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&time=1700000000000&submission=true", songID1))
	doOK(h1, fmt.Sprintf("/rest/scrobble.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&time=1700003600000&submission=true", songID1))
	doOK(h1, fmt.Sprintf("/rest/scrobble.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&submission=false", songID1))
	_ = store1.Close()

	// Phase 2: Completely DELETE library.db (keep user.db!), rebuild library.db with shifted IDs & moved file path
	for _, f := range []string{libPath, libPath + "-wal", libPath + "-shm"} {
		_ = os.Remove(f)
	}
	srv2, store2 := newSrv()
	defer store2.Close()

	tx2, _ := store2.DB.Begin()
	// Insert dummy entries first so all IDs shift
	dArt, _ := db.UpsertArtist(tx2, "Dummy Artist")
	dAlb, _ := db.UpsertAlbum(tx2, db.AlbumRecord{ArtistID: dArt, Name: "Dummy", ArtistName: "Dummy Artist", DirPath: "/music/dummy", SongCount: 1})
	_, _ = db.UpsertSong(tx2, db.SongRecord{AlbumID: dAlb, ArtistID: dArt, SourcePath: "/music/dummy/01.mp3", Title: "Dummy", Artist: "Dummy Artist", Album: "Dummy"})

	artID2, _ := db.UpsertArtist(tx2, "Yuki Kajiura")
	albID2, _ := db.UpsertAlbum(tx2, db.AlbumRecord{
		ArtistID: artID2, Name: "Fiction", ArtistName: "Yuki Kajiura", DirPath: "/music/renamed_dir/2003", Year: 2003, SongCount: 1,
	})
	songID2, _ := db.UpsertSong(tx2, db.SongRecord{
		AlbumID: albID2, ArtistID: artID2, SourcePath: "/music/renamed_dir/2003/01_moved.tak",
		TrackNo: 1, DiscNo: 1, Title: "Key of the Twilight", Artist: "Yuki Kajiura", Album: "Fiction", Year: 2003,
		DurationSec: 225, Suffix: "tak", ContentType: "audio/x-tak",
	})
	_ = tx2.Commit()

	if songID2 == songID1 {
		t.Fatalf("expected shifted song ID after rebuild, still got %d", songID2)
	}

	h2 := srv2.Handler()
	sg := doOK(h2, fmt.Sprintf("/rest/getSong.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", songID2))["song"].(map[string]any)
	if sg["starred"] == nil || sg["starred"] == "" {
		t.Fatalf("expected starred to survive library.db rebuild & path move, got %+v", sg)
	}
	if int(sg["userRating"].(float64)) != 5 {
		t.Fatalf("expected userRating=5 to survive rebuild, got %v", sg["userRating"])
	}
	if int(sg["playCount"].(float64)) != 2 {
		t.Fatalf("expected playCount=2 to survive rebuild, got %v", sg["playCount"])
	}
	if sg["played"] == nil || sg["played"] == "" {
		t.Fatalf("expected played timestamp to survive rebuild, got %+v", sg)
	}

	// Verify first_played_at < last_played_at in user.db
	statsMap, err := store2.GetPlayStatsIDMap("blazar")
	if err != nil {
		t.Fatal(err)
	}
	ps := statsMap[songID2]
	if ps.PlayCount != 2 || ps.FirstPlayedAt == "" || ps.LastPlayedAt == "" || ps.FirstPlayedAt >= ps.LastPlayedAt {
		t.Fatalf("unexpected play_stats in user.db: %+v", ps)
	}

	// Verify bookmark points to new songID2
	bms := doOK(h2, "/rest/getBookmarks.view?u=blazar&v=1.16.1&c=test&f=json")["bookmarks"].(map[string]any)["bookmark"].([]any)
	if len(bms) != 1 {
		t.Fatalf("expected 1 bookmark after rebuild, got %d", len(bms))
	}
	bmEntry := bms[0].(map[string]any)["entry"].(map[string]any)
	if bmEntry["id"] != fmt.Sprintf("%d", songID2) {
		t.Fatalf("expected bookmark entry id=%d, got %v", songID2, bmEntry["id"])
	}

	// Verify getStarred2 returns artist, album, song after rebuild
	st2 := doOK(h2, "/rest/getStarred2.view?u=blazar&v=1.16.1&c=test&f=json")["starred2"].(map[string]any)
	if len(st2["artist"].([]any)) != 1 || len(st2["album"].([]any)) != 1 || len(st2["song"].([]any)) != 1 {
		t.Fatalf("expected 1 starred artist/album/song after rebuild, got %+v", st2)
	}
}

func TestPlaylistsLifecycleAndRebuildSurvival(t *testing.T) {
	tmp := t.TempDir()
	libPath := filepath.Join(tmp, "library.db")
	userPath := filepath.Join(tmp, "user.db")

	newSrv := func() (*Server, *db.Store) {
		store, err := db.OpenWithUserDB(libPath, userPath)
		if err != nil {
			t.Fatalf("OpenWithUserDB: %v", err)
		}
		cfg := config.Default()
		cfg.DBPath = libPath
		cfg.UserDBPath = userPath
		cfg.MediaRoot = tmp
		cfg.CoverCacheDir = filepath.Join(tmp, "covers")
		seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
		srv, err := NewServer(cfg, store, nil)
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		return srv, store
	}

	srv1, store1 := newSrv()
	tx, _ := store1.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "PL Artist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{
		ArtistID: artID, Name: "PL Album", ArtistName: "PL Artist", DirPath: "/music/pl", Year: 2020, SongCount: 3,
	})
	s1, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: "/music/pl/1.flac", TrackNo: 1, DiscNo: 1, Title: "Song A", Artist: "PL Artist", Album: "PL Album", Year: 2020, DurationSec: 100, Suffix: "flac", ContentType: "audio/flac"})
	s2, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: "/music/pl/2.flac", TrackNo: 2, DiscNo: 1, Title: "Song B", Artist: "PL Artist", Album: "PL Album", Year: 2020, DurationSec: 150, Suffix: "flac", ContentType: "audio/flac"})
	s3, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: "/music/pl/3.flac", TrackNo: 3, DiscNo: 1, Title: "Song C", Artist: "PL Artist", Album: "PL Album", Year: 2020, DurationSec: 200, Suffix: "flac", ContentType: "audio/flac"})
	_ = tx.Commit()

	doJSON := func(h http.Handler, path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s -> status %d", path, rec.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return out["subsonic-response"].(map[string]any)
	}

	h1 := srv1.Handler()

	// 1. createPlaylist with [s1, s2]
	cr := doJSON(h1, fmt.Sprintf("/rest/createPlaylist.view?u=blazar&v=1.16.1&c=test&f=json&name=Favorites&songId=%d&songId=%d", s1, s2))
	pl := cr["playlist"].(map[string]any)
	plID := pl["id"].(string)
	if pl["name"] != "Favorites" || int(pl["songCount"].(float64)) != 2 || int(pl["duration"].(float64)) != 250 {
		t.Fatalf("unexpected created playlist: %+v", pl)
	}

	// 2. getPlaylists
	pls := doJSON(h1, "/rest/getPlaylists.view?u=blazar&v=1.16.1&c=test&f=json")["playlists"].(map[string]any)["playlist"].([]any)
	if len(pls) != 1 {
		t.Fatalf("expected 1 playlist, got %d", len(pls))
	}

	// 3. updatePlaylist: rename, comment, public=true, remove index 0 (Song A), add s3 (Song C) -> [Song B, Song C]
	doJSON(h1, fmt.Sprintf("/rest/updatePlaylist.view?u=blazar&v=1.16.1&c=test&f=json&playlistId=%s&name=NightMix&comment=chill&public=true&songIndexToRemove=0&songIdToAdd=%d", plID, s3))
	gp := doJSON(h1, fmt.Sprintf("/rest/getPlaylist.view?u=blazar&v=1.16.1&c=test&f=json&id=%s", plID))["playlist"].(map[string]any)
	entries := gp["entry"].([]any)
	if gp["name"] != "NightMix" || gp["comment"] != "chill" || gp["public"] != true || len(entries) != 2 {
		t.Fatalf("unexpected updated playlist: %+v", gp)
	}
	if entries[0].(map[string]any)["title"] != "Song B" || entries[1].(map[string]any)["title"] != "Song C" {
		t.Fatalf("unexpected playlist order after update: %+v", entries)
	}

	// 4. createPlaylist overwrite mode (playlistId) -> [Song A, Song C]
	ov := doJSON(h1, fmt.Sprintf("/rest/createPlaylist.view?u=blazar&v=1.16.1&c=test&f=json&playlistId=%s&songId=%d&songId=%d", plID, s1, s3))["playlist"].(map[string]any)
	ovEntries := ov["entry"].([]any)
	if len(ovEntries) != 2 || ovEntries[0].(map[string]any)["title"] != "Song A" || ovEntries[1].(map[string]any)["title"] != "Song C" {
		t.Fatalf("unexpected playlist after overwrite: %+v", ovEntries)
	}
	_ = store1.Close()

	// 5. Delete library.db and rebuild with moved paths & shifted IDs
	for _, f := range []string{libPath, libPath + "-wal", libPath + "-shm"} {
		_ = os.Remove(f)
	}
	srv2, store2 := newSrv()
	defer store2.Close()

	tx2, _ := store2.DB.Begin()
	dArt, _ := db.UpsertArtist(tx2, "Other")
	dAlb, _ := db.UpsertAlbum(tx2, db.AlbumRecord{ArtistID: dArt, Name: "Other", ArtistName: "Other", DirPath: "/music/other", SongCount: 1})
	_, _ = db.UpsertSong(tx2, db.SongRecord{AlbumID: dAlb, ArtistID: dArt, SourcePath: "/music/other/0.mp3", Title: "Other", Artist: "Other", Album: "Other"})
	art2, _ := db.UpsertArtist(tx2, "PL Artist")
	alb2, _ := db.UpsertAlbum(tx2, db.AlbumRecord{ArtistID: art2, Name: "PL Album", ArtistName: "PL Artist", DirPath: "/music/moved/pl", Year: 2020, SongCount: 2})
	s1New, _ := db.UpsertSong(tx2, db.SongRecord{AlbumID: alb2, ArtistID: art2, SourcePath: "/music/moved/pl/a.tak", TrackNo: 1, DiscNo: 1, Title: "Song A", Artist: "PL Artist", Album: "PL Album", Year: 2020, DurationSec: 100, Suffix: "tak", ContentType: "audio/x-tak"})
	s3New, _ := db.UpsertSong(tx2, db.SongRecord{AlbumID: alb2, ArtistID: art2, SourcePath: "/music/moved/pl/c.tak", TrackNo: 3, DiscNo: 1, Title: "Song C", Artist: "PL Artist", Album: "PL Album", Year: 2020, DurationSec: 200, Suffix: "tak", ContentType: "audio/x-tak"})
	_ = tx2.Commit()

	h2 := srv2.Handler()
	gp2 := doJSON(h2, fmt.Sprintf("/rest/getPlaylist.view?u=blazar&v=1.16.1&c=test&f=json&id=%s", plID))["playlist"].(map[string]any)
	e2 := gp2["entry"].([]any)
	if len(e2) != 2 || e2[0].(map[string]any)["id"] != fmt.Sprintf("%d", s1New) || e2[1].(map[string]any)["id"] != fmt.Sprintf("%d", s3New) {
		t.Fatalf("expected playlist entries to survive rebuild with new IDs (%d, %d), got %+v", s1New, s3New, e2)
	}

	// 6. deletePlaylist
	doJSON(h2, fmt.Sprintf("/rest/deletePlaylist.view?u=blazar&v=1.16.1&c=test&f=json&id=%s", plID))
	plsAfter := doJSON(h2, "/rest/getPlaylists.view?u=blazar&v=1.16.1&c=test&f=json")["playlists"].(map[string]any)
	if plsAfter["playlist"] != nil {
		t.Fatalf("expected empty playlists after delete, got %+v", plsAfter)
	}
	gpAfter := doJSON(h2, fmt.Sprintf("/rest/getPlaylist.view?u=blazar&v=1.16.1&c=test&f=json&id=%s", plID))
	if gpAfter["status"] != "failed" {
		t.Fatalf("expected failed status for deleted playlist, got %+v", gpAfter)
	}
}

func TestPlayQueueAndUserBackedLists(t *testing.T) {
	srv := setupTestServer(t)
	store := srv.store

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Queue Artist")
	alb1, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Album Frequent", ArtistName: "Queue Artist", DirPath: "/music/q1", Year: 2021, SongCount: 2})
	alb2, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Album Recent", ArtistName: "Queue Artist", DirPath: "/music/q2", Year: 2022, SongCount: 1})
	s1, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: alb1, ArtistID: artID, SourcePath: "/music/q1/1.flac", TrackNo: 1, DiscNo: 1, Title: "Track 1", Artist: "Queue Artist", Album: "Album Frequent", Year: 2021, DurationSec: 180, Suffix: "flac", ContentType: "audio/flac"})
	s2, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: alb1, ArtistID: artID, SourcePath: "/music/q1/2.flac", TrackNo: 2, DiscNo: 1, Title: "Track 2", Artist: "Queue Artist", Album: "Album Frequent", Year: 2021, DurationSec: 190, Suffix: "flac", ContentType: "audio/flac"})
	s3, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: alb2, ArtistID: artID, SourcePath: "/music/q2/1.flac", TrackNo: 1, DiscNo: 1, Title: "Track 3", Artist: "Queue Artist", Album: "Album Recent", Year: 2022, DurationSec: 200, Suffix: "flac", ContentType: "audio/flac"})
	_ = tx.Commit()

	h := srv.Handler()
	doOK := func(path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s -> status %d", path, rec.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return out["subsonic-response"].(map[string]any)
	}

	// 1. savePlayQueue & getPlayQueue
	doOK(fmt.Sprintf("/rest/savePlayQueue.view?u=blazar&v=1.16.1&c=Symfonium&f=json&id=%d&id=%d&current=%d&position=55000", s1, s3, s3))
	pq := doOK("/rest/getPlayQueue.view?u=blazar&v=1.16.1&c=Supersonic&f=json")["playQueue"].(map[string]any)
	if pq["current"] != fmt.Sprintf("%d", s3) || int64(pq["position"].(float64)) != 55000 || pq["changedBy"] != "Symfonium" {
		t.Fatalf("unexpected playQueue: %+v", pq)
	}
	entries := pq["entry"].([]any)
	if len(entries) != 2 || entries[0].(map[string]any)["title"] != "Track 1" || entries[1].(map[string]any)["title"] != "Track 3" {
		t.Fatalf("unexpected playQueue entries: %+v", entries)
	}

	// Clear playQueue with no id params
	doOK("/rest/savePlayQueue.view?u=blazar&v=1.16.1&c=Symfonium&f=json")
	pqCleared := doOK("/rest/getPlayQueue.view?u=blazar&v=1.16.1&c=Supersonic&f=json")
	if pqCleared["playQueue"] != nil {
		t.Fatalf("expected nil playQueue after clear, got %+v", pqCleared["playQueue"])
	}

	// 2. Scrobble: s1 played twice (earlier), s3 played once (later)
	doOK(fmt.Sprintf("/rest/scrobble.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&time=1700000000000", s1))
	doOK(fmt.Sprintf("/rest/scrobble.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&time=1700001000000", s1))
	doOK(fmt.Sprintf("/rest/scrobble.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&time=1700005000000", s3))

	// frequent: Album Frequent (2 plays) > Album Recent (1 play)
	freq := doOK("/rest/getAlbumList2.view?u=blazar&v=1.16.1&c=test&f=json&type=frequent")["albumList2"].(map[string]any)["album"].([]any)
	if len(freq) != 2 || freq[0].(map[string]any)["name"] != "Album Frequent" {
		t.Fatalf("unexpected frequent albums: %+v", freq)
	}

	// recent: Album Recent (1700005000) > Album Frequent (1700001000)
	rec := doOK("/rest/getAlbumList2.view?u=blazar&v=1.16.1&c=test&f=json&type=recent")["albumList2"].(map[string]any)["album"].([]any)
	if len(rec) != 2 || rec[0].(map[string]any)["name"] != "Album Recent" {
		t.Fatalf("unexpected recent albums: %+v", rec)
	}

	// highest: rate alb2=5, s2 (in alb1)=3 -> Album Recent (5.0) > Album Frequent (3.0)
	doOK(fmt.Sprintf("/rest/setRating.view?u=blazar&v=1.16.1&c=test&f=json&id=al-%d&rating=5", alb2))
	doOK(fmt.Sprintf("/rest/setRating.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&rating=3", s2))
	high := doOK("/rest/getAlbumList2.view?u=blazar&v=1.16.1&c=test&f=json&type=highest")["albumList2"].(map[string]any)["album"].([]any)
	if len(high) != 2 || high[0].(map[string]any)["name"] != "Album Recent" {
		t.Fatalf("unexpected highest albums: %+v", high)
	}

	// getTopSongs: Track 1 (2 plays) > Track 3 (1 play) > Track 2 (0 plays)
	top := doOK("/rest/getTopSongs.view?u=blazar&v=1.16.1&c=test&f=json&artist=Queue+Artist&count=10")["topSongs"].(map[string]any)["song"].([]any)
	if len(top) != 3 || top[0].(map[string]any)["title"] != "Track 1" || top[1].(map[string]any)["title"] != "Track 3" {
		t.Fatalf("unexpected topSongs order: %+v", top)
	}
}

func TestUIDSelfHealingTagEditAndDisambiguation(t *testing.T) {
	tmp := t.TempDir()
	libPath := filepath.Join(tmp, "library.db")
	userPath := filepath.Join(tmp, "user.db")

	store, err := db.OpenWithUserDB(libPath, userPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Default()
	cfg.DBPath = libPath
	cfg.UserDBPath = userPath
	cfg.MediaRoot = "/music"
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Insert two tracks with IDENTICAL (title, album, artist, year) but different content_fp & duration (Studio vs Live)
	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Same Artist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Same Album", ArtistName: "Same Artist", DirPath: "/music/same", Year: 2020, SongCount: 2})
	studioID, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: "/music/same/01_studio.flac",
		TrackNo: 1, DiscNo: 1, Title: "Duplicate Title", Artist: "Same Artist", Album: "Same Album", Year: 2020,
		DurationSec: 210, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_studio_1111",
	})
	liveID, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: "/music/same/02_live.flac",
		TrackNo: 2, DiscNo: 1, Title: "Duplicate Title", Artist: "Same Artist", Album: "Same Album", Year: 2020,
		DurationSec: 340, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_live_2222",
	})
	_ = tx.Commit()

	h := srv.Handler()
	doOK := func(path string) map[string]any {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out["subsonic-response"].(map[string]any)
	}

	// 1. Star & rate ONLY the Studio version -> Live version must NOT collide!
	doOK(fmt.Sprintf("/rest/star.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", studioID))
	doOK(fmt.Sprintf("/rest/setRating.view?u=blazar&v=1.16.1&c=test&f=json&id=%d&rating=5", studioID))

	liveResp := doOK(fmt.Sprintf("/rest/getSong.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", liveID))["song"].(map[string]any)
	if liveResp["starred"] != nil || liveResp["userRating"] != nil {
		t.Fatalf("live track collided with studio track! got %+v", liveResp)
	}

	// 2. Edit tags AND content_fp IN-PLACE on Studio track (same rel_path) -> must match via (rel_path, cue_index) and self-heal content_fp!
	_, err = store.DB.Exec(`
		UPDATE songs SET title = 'Duplicate Title (Remastered)', year = 2024, content_fp = 'fp_studio_edited_3333'
		WHERE id = ?
	`, studioID)
	if err != nil {
		t.Fatal(err)
	}
	studioResp := doOK(fmt.Sprintf("/rest/getSong.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", studioID))["song"].(map[string]any)
	if studioResp["starred"] == nil || int(studioResp["userRating"].(float64)) != 5 {
		t.Fatalf("expected studio track star/rating to survive in-place tag+fp edit, got %+v", studioResp)
	}

	// 3. Now MOVE the edited Studio track to a brand new path -> self-healed content_fp ('fp_studio_edited_3333') must catch it!
	_, err = store.DB.Exec(`UPDATE songs SET source_path = '/music/moved_again/studio_new.flac' WHERE id = ?`, studioID)
	if err != nil {
		t.Fatal(err)
	}
	studioMoved := doOK(fmt.Sprintf("/rest/getSong.view?u=blazar&v=1.16.1&c=test&f=json&id=%d", studioID))["song"].(map[string]any)
	if studioMoved["starred"] == nil || int(studioMoved["userRating"].(float64)) != 5 {
		t.Fatalf("expected self-healed content_fp to survive subsequent move, got %+v", studioMoved)
	}
}

func TestStreamSmoothNetworkSwitch(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeMode = config.TranscodeLossless
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeBitRate = 128
	cfg.TranscodeWhitelist = "127.0.0.1"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	mkFlac := func(name string) string {
		p := filepath.Join(tmp, name)
		data := make([]byte, 128)
		copy(data, "fLaC-dummy-payload-"+name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p1, p2, p3 := mkFlac("01.flac"), mkFlac("02.flac"), mkFlac("03.flac")

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Switch Artist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Switch Album", ArtistName: "Switch Artist", DirPath: tmp, SongCount: 3})
	s1, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: p1, TrackNo: 1, DiscNo: 1, Title: "T1", Artist: "Switch Artist", Album: "Switch Album", DurationSec: 180, Suffix: "flac", ContentType: "audio/flac", BitRate: 1000})
	s2, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: p2, TrackNo: 2, DiscNo: 1, Title: "T2", Artist: "Switch Artist", Album: "Switch Album", DurationSec: 180, Suffix: "flac", ContentType: "audio/flac", BitRate: 1000})
	s3, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: p3, TrackNo: 3, DiscNo: 1, Title: "T3", Artist: "Switch Artist", Album: "Switch Album", DurationSec: 180, Suffix: "flac", ContentType: "audio/flac", BitRate: 1000})
	_ = tx.Commit()

	doReq := func(h http.Handler, method, path, remoteAddr, rangeHdr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = remoteAddr
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	h := srv.Handler()

	// On Wi-Fi (whitelisted): start T1 and pre-cache T2
	r1 := doReq(h, http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", s1), "127.0.0.1:5000", "bytes=0-31")
	r2 := doReq(h, http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", s2), "127.0.0.1:5001", "bytes=0-31")
	if r1.Code != http.StatusPartialContent || !strings.HasPrefix(r1.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("Wi-Fi T1 failed: code=%d etag=%s", r1.Code, r1.Header().Get("ETag"))
	}
	if r2.Code != http.StatusPartialContent || !strings.HasPrefix(r2.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("Wi-Fi T2 precache failed: code=%d etag=%s", r2.Code, r2.Header().Get("ETag"))
	}

	// Switch to 4G (non-whitelisted 203.0.113.9): T1 and pre-cached T2 resume cleanly as 206 raw
	r1Cont := doReq(h, http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", s1), "203.0.113.9:6000", "bytes=32-63")
	r2Cont := doReq(h, http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", s2), "203.0.113.9:6001", "bytes=32-63")
	if r1Cont.Code != http.StatusPartialContent || r1Cont.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("4G T1 continuation should stay 206 flac, got code=%d ct=%s", r1Cont.Code, r1Cont.Header().Get("Content-Type"))
	}
	if r2Cont.Code != http.StatusPartialContent || r2Cont.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("4G T2 precache continuation should stay 206 flac, got code=%d ct=%s", r2Cont.Code, r2Cont.Header().Get("Content-Type"))
	}

	// New track T3 on 4G immediately switches to Opus transcode
	r3New := doReq(h, http.MethodHead, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", s3), "203.0.113.9:6002", "")
	if r3New.Code != http.StatusOK || r3New.Header().Get("Content-Type") != "audio/ogg" || !strings.HasPrefix(r3New.Header().Get("ETag"), `"tx-`) {
		t.Fatalf("4G new T3 should transcode to audio/ogg with tx ETag, got code=%d ct=%s etag=%s", r3New.Code, r3New.Header().Get("Content-Type"), r3New.Header().Get("ETag"))
	}
}

func TestTranscodeCacheRangeSeekingAndPrune(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	txDir := filepath.Join(tmp, "transcode")
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = txDir
	cfg.TranscodeCacheMaxMB = 1
	cfg.TranscodeMode = config.TranscodeLossless
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeBitRate = 128
	cfg.TranscodeWhitelist = "127.0.0.1"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Generate a real 2-second FLAC audio file via ffmpeg
	srcFlac := filepath.Join(tmp, "disc.flac")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "flac", srcFlac).CombinedOutput(); err != nil {
		t.Fatalf("generate test flac failed: %v (%s)", err, string(out))
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Seek Artist")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Seek Album", ArtistName: "Seek Artist", DirPath: tmp, SongCount: 1})
	cueID, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: srcFlac, CueIndex: 1, TrackNo: 1, DiscNo: 1,
		Title: "Seekable CUE Track", Artist: "Seek Artist", Album: "Seek Album",
		StartSec: 0, DurationSec: 1.5, IsCueTrack: true, Suffix: "flac", ContentType: "audio/flac", BitRate: 900, ContentFP: "fp_seek_cue_01",
	})
	_ = tx.Commit()

	h := srv.Handler()
	// 1. Whitelisted Wi-Fi CUE track -> slices to FLAC cache file and serves Range 206!
	req1 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", cueID), nil)
	req1.RemoteAddr = "127.0.0.1:5000"
	req1.Header.Set("Range", "bytes=0-1023")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content for CUE FLAC, got %d body=%s", rec1.Code, rec1.Body.String())
	}
	if rec1.Header().Get("Accept-Ranges") != "bytes" || rec1.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("unexpected headers: Accept-Ranges=%q CT=%q", rec1.Header().Get("Accept-Ranges"), rec1.Header().Get("Content-Type"))
	}
	if rec1.Body.Len() != 1024 {
		t.Fatalf("expected 1024 bytes, got %d", rec1.Body.Len())
	}

	// 2. Seek to middle (Range: bytes=2048-3071) -> instant cache hit 206!
	req2 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", cueID), nil)
	req2.RemoteAddr = "127.0.0.1:5001"
	req2.Header.Set("Range", "bytes=2048-3071")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusPartialContent || rec2.Body.Len() != 1024 {
		t.Fatalf("expected 206 with 1024 bytes on seek, got code=%d len=%d", rec2.Code, rec2.Body.Len())
	}

	// 3. Test LRU pruning when cache exceeds 1 MB
	oldFile := filepath.Join(txDir, "oldest_dummy.flac")
	newFile := filepath.Join(txDir, "newest_dummy.flac")
	blob := make([]byte, 700*1024)
	_ = os.WriteFile(oldFile, blob, 0o644)
	_ = os.WriteFile(newFile, blob, 0o644)
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldFile, past, past)

	srv.pruneTranscodeCache()
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected oldest_dummy.flac to be evicted by LRU prune")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("expected newest_dummy.flac to be retained: %v", err)
	}
}

func TestCueTracksHaveUniqueVirtualPath(t *testing.T) {
	srv := setupTestServer(t)
	c1 := srv.toChild(db.SongRecord{
		ID: 1, AlbumID: 1, ArtistID: 1, SourcePath: filepath.Join(srv.currentCfg().MediaRoot, "mix/set.mp3"),
		IsCueTrack: true, CueIndex: 1, TrackNo: 1, DurationSec: 200, BitRate: 192, SizeBytes: 80000000, Suffix: "mp3", ContentType: "audio/mpeg",
	}, "", true)
	c2 := srv.toChild(db.SongRecord{
		ID: 2, AlbumID: 1, ArtistID: 1, SourcePath: filepath.Join(srv.currentCfg().MediaRoot, "mix/set.mp3"),
		IsCueTrack: true, CueIndex: 2, TrackNo: 2, DurationSec: 300, BitRate: 192, SizeBytes: 80000000, Suffix: "mp3", ContentType: "audio/mpeg",
	}, "", true)
	if c1.Path == c2.Path {
		t.Fatalf("expected unique paths for CUE tracks, both got %q", c1.Path)
	}
	if c1.Path != "mix/set [Track 01].mp3" || c2.Path != "mix/set [Track 02].mp3" {
		t.Fatalf("unexpected virtual paths: c1=%q c2=%q", c1.Path, c2.Path)
	}
	if c1.Size >= 80000000 || c1.Size <= 0 {
		t.Fatalf("expected estimated per-track size, got %d", c1.Size)
	}
}

func TestLossyCueRawDoesNotBloatToFlac(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	txDir := filepath.Join(tmp, "transcode")
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = txDir
	cfg.TranscodeCacheMaxMB = 64
	cfg.TranscodeWhitelist = "127.0.0.1"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	srcMP3 := filepath.Join(tmp, "djmix.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "libmp3lame", "-b:a", "192k", srcMP3).CombinedOutput(); err != nil {
		t.Fatalf("generate test mp3 failed: %v (%s)", err, string(out))
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "DJ")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Mix", ArtistName: "DJ", DirPath: tmp, SongCount: 1})
	mixID, _ := db.UpsertSong(tx, db.SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: srcMP3, CueIndex: 1, TrackNo: 1, DiscNo: 1,
		Title: "Mix Track 1", Artist: "DJ", Album: "Mix",
		StartSec: 0, DurationSec: 1.5, IsCueTrack: true, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_mix_raw_01",
	})
	_ = tx.Commit()

	// Client explicitly sends format=raw&maxBitRate=0 (like Supersonic) on a lossy MP3 CUE track
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=supersonic&id=%d&format=raw&maxBitRate=0", mixID), nil)
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("expected audio/mpeg (stream copy), NOT audio/flac! got %q", ct)
	}
	entries, _ := os.ReadDir(txDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".flac") {
			t.Fatalf("lossy MP3 CUE track must never create a .flac cache file: %s", e.Name())
		}
	}
}

func TestCueNextTrackPrefetchDebounceAndCancel(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	txDir := filepath.Join(tmp, "transcode")
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = txDir
	cfg.TranscodeCacheMaxMB = 64
	cfg.TranscodeWhitelist = "127.0.0.1"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Shorten debounce delay for fast unit testing
	srv.cuePrefetcher = newCuePrefetcher(100 * time.Millisecond)

	// Generate a 3-second MP3 representing a 3-track multi-track file (1s each, labeled as 60s duration in DB for tail-window math)
	srcMP3 := filepath.Join(tmp, "mix3.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=3", "-c:a", "libmp3lame", "-b:a", "192k", srcMP3).CombinedOutput(); err != nil {
		t.Fatalf("generate test mp3: %v (%s)", err, string(out))
	}
	otherMP3 := filepath.Join(tmp, "other.mp3")
	_ = os.WriteFile(otherMP3, []byte("dummy-other-mp3"), 0o644)

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Mix DJ")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Mix3", ArtistName: "Mix DJ", DirPath: tmp, SongCount: 4})
	t1, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: srcMP3, CueIndex: 1, TrackNo: 1, DiscNo: 1, Title: "T1", Artist: "Mix DJ", Album: "Mix3", StartSec: 0, DurationSec: 60, IsCueTrack: true, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_pref_t1"})
	t2, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: srcMP3, CueIndex: 2, TrackNo: 2, DiscNo: 1, Title: "T2", Artist: "Mix DJ", Album: "Mix3", StartSec: 1, DurationSec: 60, IsCueTrack: true, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_pref_t2"})
	t3, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: srcMP3, CueIndex: 3, TrackNo: 3, DiscNo: 1, Title: "T3", Artist: "Mix DJ", Album: "Mix3", StartSec: 2, DurationSec: 60, IsCueTrack: true, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_pref_t3"})
	otherID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: otherMP3, TrackNo: 4, DiscNo: 1, Title: "Other", Artist: "Mix DJ", Album: "Mix3", DurationSec: 60, IsCueTrack: false, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_pref_other"})
	_ = tx.Commit()

	h := srv.Handler()
	doRange := func(id int64, rangeHdr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/stream.view?u=blazar&v=1.16.1&c=Symfonium&id=%d", id), nil)
		req.RemoteAddr = "127.0.0.1:5000"
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Prime T1 cache from start (bytes=0-) -> must NOT prefetch T2
	_ = doRange(t1, "bytes=0-1023")
	time.Sleep(180 * time.Millisecond)
	t2Path := filepath.Join(txDir, "fp_pref_t2_mp3_0.mp3")
	if _, err := os.Stat(t2Path); err == nil {
		t.Fatalf("bytes=0- should NOT trigger T2 prefetch")
	}

	// 2. Seek into last 20s of T1 (80% of file size) -> after 100ms debounce, T2 MUST be prefetched!
	t1Path := filepath.Join(txDir, "fp_pref_t1_mp3_0.mp3")
	st1, err := os.Stat(t1Path)
	if err != nil {
		t.Fatalf("expected T1 cache file: %v", err)
	}
	tailOff := int64(float64(st1.Size()) * 0.90)
	_ = doRange(t1, fmt.Sprintf("bytes=%d-", tailOff))

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := os.Stat(t2Path); err == nil && st.Size() > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st, err := os.Stat(t2Path); err != nil || st.Size() == 0 {
		t.Fatalf("expected T2 to be prefetched after tail seek + debounce, err=%v", err)
	}

	// 3. Playlist/other-song cancellation: seek into tail of T2, then immediately request Other song within 100ms -> T3 must NOT be prefetched!
	st2, _ := os.Stat(t2Path)
	tailOff2 := int64(float64(st2.Size()) * 0.90)
	_ = doRange(t2, fmt.Sprintf("bytes=%d-", tailOff2))
	_ = doRange(otherID, "bytes=0-")
	time.Sleep(250 * time.Millisecond)
	t3Path := filepath.Join(txDir, "fp_pref_t3_mp3_0.mp3")
	if _, err := os.Stat(t3Path); err == nil {
		t.Fatalf("expected T3 prefetch to be canceled when client requested another song")
	}

	// 4. Seek-back cancellation: seek into tail of T2, then immediately seek back to 10% -> T3 must NOT be prefetched!
	_ = doRange(t2, fmt.Sprintf("bytes=%d-", tailOff2))
	_ = doRange(t2, fmt.Sprintf("bytes=%d-", st2.Size()/10))
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(t3Path); err == nil {
		t.Fatalf("expected T3 prefetch to be canceled when client seeked back from tail")
	}
	_ = t3
}

func TestTranscodeOverrideLowerBoundAndDownloadIsolation(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	flacPath := filepath.Join(tmp, "track.flac")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "flac", flacPath).CombinedOutput(); err != nil {
		t.Fatalf("generate test flac: %v (%s)", err, string(out))
	}

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Art")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Alb", ArtistName: "Art", DirPath: tmp, SongCount: 1})
	flacID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: flacPath, TrackNo: 1, DiscNo: 1, Title: "FLAC", Artist: "Art", Album: "Alb", DurationSec: 1, Suffix: "flac", ContentType: "audio/flac", BitRate: 900, ContentFP: "fp_ov_flac"})
	_ = tx.Commit()

	// Case 1: override=true, non-whitelisted, mode=lossless, opus 128k
	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.TranscodeMode = config.TranscodeLossless
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeBitRate = 128
	cfg.TranscodeOverride = true
	cfg.TranscodeWhitelist = "127.0.0.1"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	doReq := func(method, target, remoteIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = remoteIP + ":5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Client asks for raw on 4G -> forced to opus 128k
	rRaw := doReq(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c1&id=%d&format=raw", flacID), "203.0.113.10")
	if rRaw.Code != http.StatusOK || rRaw.Header().Get("Content-Type") != "audio/ogg" || rRaw.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-128"`, flacID) {
		t.Fatalf("override raw on 4G want audio/ogg tx-128, got code=%d ct=%s etag=%s", rRaw.Code, rRaw.Header().Get("Content-Type"), rRaw.Header().Get("ETag"))
	}

	// Client asks for mp3 320k on 4G -> keeps client lossy format (mp3) and caps bitrate to 128k
	rMp3 := doReq(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c2&id=%d&format=mp3&maxBitRate=320", flacID), "203.0.113.10")
	if rMp3.Code != http.StatusOK || rMp3.Header().Get("Content-Type") != "audio/mpeg" || rMp3.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-mp3-128"`, flacID) {
		t.Fatalf("override mp3 320k on 4G want audio/mpeg tx-128, got code=%d ct=%s etag=%s", rMp3.Code, rMp3.Header().Get("Content-Type"), rMp3.Header().Get("ETag"))
	}

	// Client asks for opus 96k on 4G -> respects lower client bitrate 96k
	rLow := doReq(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c3&id=%d&format=opus&maxBitRate=96", flacID), "203.0.113.10")
	if rLow.Code != http.StatusOK || rLow.Header().Get("Content-Type") != "audio/ogg" || rLow.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-96"`, flacID) {
		t.Fatalf("override opus 96k on 4G want audio/ogg tx-96, got code=%d ct=%s etag=%s", rLow.Code, rLow.Header().Get("Content-Type"), rLow.Header().Get("ETag"))
	}

	// /rest/download must NOT be affected by override
	rDl := doReq(http.MethodHead, fmt.Sprintf("/rest/download.view?u=u&v=1.16.1&c=c4&id=%d&format=opus&maxBitRate=64", flacID), "203.0.113.10")
	if rDl.Code != http.StatusOK || rDl.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("download must ignore override and stay audio/flac, got code=%d ct=%s", rDl.Code, rDl.Header().Get("Content-Type"))
	}

	// Case 2: override=false (default) -> client format=raw still wins
	cfg.TranscodeOverride = false
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srvOff, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqOff := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c5&id=%d&format=raw", flacID), nil)
	reqOff.RemoteAddr = "203.0.113.10:5000"
	recOff := httptest.NewRecorder()
	srvOff.Handler().ServeHTTP(recOff, reqOff)
	if recOff.Code != http.StatusOK || recOff.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("override=false raw should stay audio/flac, got code=%d ct=%s", recOff.Code, recOff.Header().Get("Content-Type"))
	}
}

func TestLossyMinBitRateAndMpcCompat(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mp3LowPath := filepath.Join(tmp, "low192.mp3")
	mp3HighPath := filepath.Join(tmp, "high320.mp3")
	mpcPath := filepath.Join(tmp, "track.mpc")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", "-b:a", "192k", mp3LowPath).CombinedOutput(); err != nil {
		t.Fatalf("generate low mp3: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", "-b:a", "320k", mp3HighPath).CombinedOutput(); err != nil {
		t.Fatalf("generate high mp3: %v (%s)", err, string(out))
	}
	_ = os.WriteFile(mpcPath, []byte("mpc-stub"), 0o644)

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Art")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Alb", ArtistName: "Art", DirPath: tmp, SongCount: 3})
	lowID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mp3LowPath, TrackNo: 1, DiscNo: 1, Title: "MP3-192", Artist: "Art", Album: "Alb", DurationSec: 1, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_mp3_192"})
	highID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mp3HighPath, TrackNo: 2, DiscNo: 1, Title: "MP3-320", Artist: "Art", Album: "Alb", DurationSec: 1, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 320, ContentFP: "fp_mp3_320"})
	mpcID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mpcPath, TrackNo: 3, DiscNo: 1, Title: "MPC-180", Artist: "Art", Album: "Alb", DurationSec: 1, Suffix: "mpc", ContentType: "audio/x-musepack", BitRate: 180, ContentFP: "fp_mpc_180"})
	_ = tx.Commit()

	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.TranscodeMode = config.TranscodeAll
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeBitRate = 128
	cfg.TranscodeLossyMinBitRate = 256
	cfg.TranscodeMpcFormat = "opus"
	cfg.TranscodeMpcBitRate = 192
	cfg.TranscodeWhitelist = "127.0.0.1"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	doHead := func(target, remoteIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodHead, target, nil)
		req.RemoteAddr = remoteIP + ":5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 192k MP3 < 256k threshold: skipped under mode=all AND even when client asks for opus 128k
	rLowAuto := doHead(fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c1&id=%d", lowID), "203.0.113.10")
	if rLowAuto.Code != http.StatusOK || rLowAuto.Header().Get("Content-Type") != "audio/mpeg" || !strings.HasPrefix(rLowAuto.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("192k mp3 under mode=all should serve direct, got code=%d ct=%s etag=%s", rLowAuto.Code, rLowAuto.Header().Get("Content-Type"), rLowAuto.Header().Get("ETag"))
	}
	rLowClient := doHead(fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c2&id=%d&format=opus&maxBitRate=128", lowID), "203.0.113.10")
	if rLowClient.Code != http.StatusOK || rLowClient.Header().Get("Content-Type") != "audio/mpeg" || !strings.HasPrefix(rLowClient.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("192k mp3 with client opus request should skip re-encode, got code=%d ct=%s etag=%s", rLowClient.Code, rLowClient.Header().Get("Content-Type"), rLowClient.Header().Get("ETag"))
	}

	// 320k MP3 >= 256k threshold: transcodes to opus 128k on 4G
	rHigh := doHead(fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c3&id=%d", highID), "203.0.113.10")
	if rHigh.Code != http.StatusOK || rHigh.Header().Get("Content-Type") != "audio/ogg" || rHigh.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-128"`, highID) {
		t.Fatalf("320k mp3 should transcode to audio/ogg tx-128, got code=%d ct=%s etag=%s", rHigh.Code, rHigh.Header().Get("Content-Type"), rHigh.Header().Get("ETag"))
	}

	// 180k MPC is exempt from 256k threshold: whitelisted uses TranscodeMpcFormat (opus 192k)
	rMpcLan := doHead(fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c4&id=%d", mpcID), "127.0.0.1")
	if rMpcLan.Code != http.StatusOK || rMpcLan.Header().Get("Content-Type") != "audio/ogg" || rMpcLan.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-192"`, mpcID) {
		t.Fatalf("mpc on LAN should transcode to audio/ogg tx-192, got code=%d ct=%s etag=%s", rMpcLan.Code, rMpcLan.Header().Get("Content-Type"), rMpcLan.Header().Get("ETag"))
	}

	// Switching MPC compat format to mp3 @ 256k
	cfg.TranscodeMpcFormat = "mp3"
	cfg.TranscodeMpcBitRate = 256
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srvMpcMp3, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqMpcMp3 := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c5&id=%d&format=raw", mpcID), nil)
	reqMpcMp3.RemoteAddr = "127.0.0.1:5000"
	recMpcMp3 := httptest.NewRecorder()
	srvMpcMp3.Handler().ServeHTTP(recMpcMp3, reqMpcMp3)
	if recMpcMp3.Code != http.StatusOK || recMpcMp3.Header().Get("Content-Type") != "audio/mpeg" || recMpcMp3.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-mp3-256"`, mpcID) {
		t.Fatalf("mpc mp3 compat with raw req should transcode to audio/mpeg tx-256, got code=%d ct=%s etag=%s", recMpcMp3.Code, recMpcMp3.Header().Get("Content-Type"), recMpcMp3.Header().Get("ETag"))
	}

	// Check toChild advertises transcoded suffix/contentType consistently
	mpcSong, _ := srvMpcMp3.store.GetSongByID(mpcID)
	child := srvMpcMp3.toChild(*mpcSong, "", true)
	if child.TranscodedSuffix != "mp3" || child.TranscodedContentType != "audio/mpeg" {
		t.Fatalf("toChild for mpc on LAN want mp3/audio/mpeg, got %s/%s", child.TranscodedSuffix, child.TranscodedContentType)
	}

	// Setting mpc_format=mpc serves .mpc directly without transcoding
	cfg.TranscodeMpcFormat = "mpc"
	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srvMpcDirect, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqMpcDirect := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=c6&id=%d", mpcID), nil)
	reqMpcDirect.RemoteAddr = "127.0.0.1:5000"
	recMpcDirect := httptest.NewRecorder()
	srvMpcDirect.Handler().ServeHTTP(recMpcDirect, reqMpcDirect)
	if recMpcDirect.Code != http.StatusOK || recMpcDirect.Header().Get("Content-Type") != "audio/x-musepack" || !strings.HasPrefix(recMpcDirect.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("mpc direct mode on LAN want audio/x-musepack raw ETag, got code=%d ct=%s etag=%s", recMpcDirect.Code, recMpcDirect.Header().Get("Content-Type"), recMpcDirect.Header().Get("ETag"))
	}
	childDirect := srvMpcDirect.toChild(*mpcSong, "", true)
	if childDirect.TranscodedSuffix != "" || childDirect.TranscodedContentType != "" {
		t.Fatalf("toChild for mpc direct mode should omit transcoded fields, got %s/%s", childDirect.TranscodedSuffix, childDirect.TranscodedContentType)
	}
}

func TestInterceptLossyToFlacRequest(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mpcPath := filepath.Join(tmp, "track.mpc")
	mp3HighPath := filepath.Join(tmp, "high320.mp3")
	mp3LowPath := filepath.Join(tmp, "low192.mp3")
	_ = os.WriteFile(mpcPath, []byte("mpc-stub"), 0o644)
	_ = os.WriteFile(mp3HighPath, []byte("mp3-320-stub"), 0o644)
	_ = os.WriteFile(mp3LowPath, []byte("mp3-192-stub"), 0o644)

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Art")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Alb", ArtistName: "Art", DirPath: tmp, SongCount: 3})
	mpcID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mpcPath, TrackNo: 1, DiscNo: 1, Title: "MPC-278", Artist: "Art", Album: "Alb", DurationSec: 10, Suffix: "mpc", ContentType: "audio/x-musepack", BitRate: 278, ContentFP: "fp_int_mpc"})
	highID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mp3HighPath, TrackNo: 2, DiscNo: 1, Title: "MP3-320", Artist: "Art", Album: "Alb", DurationSec: 10, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 320, ContentFP: "fp_int_320"})
	lowID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mp3LowPath, TrackNo: 3, DiscNo: 1, Title: "MP3-192", Artist: "Art", Album: "Alb", DurationSec: 10, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 192, ContentFP: "fp_int_192"})
	_ = tx.Commit()

	doHead := func(cfg config.Config, songID int64, remoteIP string) *httptest.ResponseRecorder {
		seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
		srv, err := NewServer(cfg, store, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/rest/stream.view?u=u&v=1.16.1&c=Symfonium&id=%d&format=flac", songID), nil)
		req.RemoteAddr = remoteIP + ":5000"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	baseCfg := config.Default()
	baseCfg.MediaRoot = tmp
	baseCfg.CoverCacheDir = filepath.Join(tmp, "covers")
	baseCfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	baseCfg.TranscodeWhitelist = "127.0.0.1"
	baseCfg.TranscodeFormat = "opus"
	baseCfg.TranscodeBitRate = 128
	baseCfg.TranscodeLossyMinBitRate = 256

	// 1. MPC with mpc_format=opus 160k on LAN -> intercepted to opus 160k
	cfg1 := baseCfg
	cfg1.TranscodeMode = config.TranscodeLossless
	cfg1.TranscodeMpcFormat = "opus"
	cfg1.TranscodeMpcBitRate = 160
	r1 := doHead(cfg1, mpcID, "127.0.0.1")
	if r1.Code != http.StatusOK || r1.Header().Get("Content-Type") != "audio/ogg" || r1.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-160"`, mpcID) {
		t.Fatalf("mpc opus compat + flac req want audio/ogg tx-160, got code=%d ct=%s etag=%s", r1.Code, r1.Header().Get("Content-Type"), r1.Header().Get("ETag"))
	}

	// 2. MPC with mpc_format=mpc (direct) on LAN + mode=lossless (format=opus 128k) -> intercepted to configured opus 128k
	cfg2 := baseCfg
	cfg2.TranscodeMode = config.TranscodeLossless
	cfg2.TranscodeMpcFormat = "mpc"
	r2 := doHead(cfg2, mpcID, "127.0.0.1")
	if r2.Code != http.StatusOK || r2.Header().Get("Content-Type") != "audio/ogg" || r2.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-128"`, mpcID) {
		t.Fatalf("mpc direct + flac req with opus 128k config want audio/ogg tx-128, got code=%d ct=%s etag=%s", r2.Code, r2.Header().Get("Content-Type"), r2.Header().Get("ETag"))
	}

	// 3. 320k MP3 on 4G with mode=all -> intercepted to configured opus 128k
	cfg3 := baseCfg
	cfg3.TranscodeMode = config.TranscodeAll
	r3 := doHead(cfg3, highID, "203.0.113.10")
	if r3.Code != http.StatusOK || r3.Header().Get("Content-Type") != "audio/ogg" || r3.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-128"`, highID) {
		t.Fatalf("320k mp3 mode=all + flac req want audio/ogg tx-128, got code=%d ct=%s etag=%s", r3.Code, r3.Header().Get("Content-Type"), r3.Header().Get("ETag"))
	}

	// 4. 320k MP3 with mode=none -> intercepted to configured TranscodeFormat/TranscodeBitRate (opus 128k)
	cfg4 := baseCfg
	cfg4.TranscodeMode = config.TranscodeNone
	r4 := doHead(cfg4, highID, "203.0.113.10")
	if r4.Code != http.StatusOK || r4.Header().Get("Content-Type") != "audio/ogg" || r4.Header().Get("ETag") != fmt.Sprintf(`"tx-%d-ogg-128"`, highID) {
		t.Fatalf("320k mp3 mode=none + flac req want audio/ogg tx-128, got code=%d ct=%s etag=%s", r4.Code, r4.Header().Get("Content-Type"), r4.Header().Get("ETag"))
	}

	// 5. 192k MP3 with mode=lossless -> intercepted, then skipped by lossy_min_bitrate (direct raw mp3)
	cfg5 := baseCfg
	cfg5.TranscodeMode = config.TranscodeLossless
	r5 := doHead(cfg5, lowID, "203.0.113.10")
	if r5.Code != http.StatusOK || r5.Header().Get("Content-Type") != "audio/mpeg" || !strings.HasPrefix(r5.Header().Get("ETag"), `"raw-`) {
		t.Fatalf("192k mp3 + flac req should serve direct raw mp3, got code=%d ct=%s etag=%s", r5.Code, r5.Header().Get("Content-Type"), r5.Header().Get("ETag"))
	}
}

func TestServerReloadAppliesLowRiskOnly(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Default()
	cfg.Listen = "127.0.0.1:34533"
	cfg.MediaRoot = tmp
	cfg.DBPath = filepath.Join(tmp, "library.db")
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.TranscodeMode = config.TranscodeLossless
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeBitRate = 128
	cfg.TranscodeWhitelist = "127.0.0.1"
	cfg.LogLevel = "info"

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	next := cfg
	// Attempt to change restart-only fields (must be ignored).
	next.Listen = "0.0.0.0:9999"
	next.MediaRoot = "/should-not-change"
	next.DBPath = "/should-not-change.db"
	next.ScanInterval = "1h"
	// Change reloadable fields (must apply).
	next.TranscodeMode = config.TranscodeAll
	next.TranscodeFormat = "mp3"
	next.TranscodeBitRate = 192
	next.TranscodeOverride = true
	next.LogLevel = "debug"

	srv.Reload(next)
	got := srv.currentCfg()
	if got.Listen != "127.0.0.1:34533" || got.MediaRoot != tmp || got.DBPath != cfg.DBPath || got.ScanInterval != cfg.ScanInterval {
		t.Fatalf("restart-only fields must not change on reload: got listen=%q root=%q db=%q scan=%q", got.Listen, got.MediaRoot, got.DBPath, got.ScanInterval)
	}
	if got.TranscodeMode != config.TranscodeAll || got.TranscodeFormat != "mp3" || got.TranscodeBitRate != 192 || !got.TranscodeOverride {
		t.Fatalf("transcode fields should reload: got %+v", got)
	}
	if got.LogLevel != "debug" {
		t.Fatalf("log field should reload: got level=%q", got.LogLevel)
	}
}

func TestLossyUnsupportedTargetsAndCueConsistency(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mp3Path := filepath.Join(tmp, "high320.mp3")
	m4aCuePath := filepath.Join(tmp, "mix.m4a")
	flacCuePath := filepath.Join(tmp, "disc.flac")
	_ = os.WriteFile(mp3Path, []byte("mp3-stub"), 0o644)
	_ = os.WriteFile(m4aCuePath, []byte("m4a-stub"), 0o644)
	_ = os.WriteFile(flacCuePath, []byte("flac-stub"), 0o644)

	tx, _ := store.DB.Begin()
	artID, _ := db.UpsertArtist(tx, "Art")
	albID, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: artID, Name: "Alb", ArtistName: "Art", DirPath: tmp, SongCount: 3})
	mp3ID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: mp3Path, TrackNo: 1, DiscNo: 1, Title: "MP3-320", Artist: "Art", Album: "Alb", DurationSec: 60, Suffix: "mp3", ContentType: "audio/mpeg", BitRate: 320, ContentFP: "fp_reg_mp3"})
	m4aCueID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: m4aCuePath, CueIndex: 1, TrackNo: 2, DiscNo: 1, Title: "M4A-CUE", Artist: "Art", Album: "Alb", StartSec: 0, DurationSec: 60, IsCueTrack: true, Suffix: "m4a", ContentType: "audio/mp4", BitRate: 320, ContentFP: "fp_reg_m4a_cue"})
	flacCueID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albID, ArtistID: artID, SourcePath: flacCuePath, CueIndex: 1, TrackNo: 3, DiscNo: 1, Title: "FLAC-CUE", Artist: "Art", Album: "Alb", StartSec: 0, DurationSec: 60, IsCueTrack: true, Suffix: "flac", ContentType: "audio/flac", BitRate: 900, ContentFP: "fp_reg_flac_cue"})
	_ = tx.Commit()
	seedTestUsers(t, store, "u")

	doHead := func(cfg config.Config, query, remoteIP string) *httptest.ResponseRecorder {
		srv, err := NewServer(cfg, store, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodHead, "/rest/stream.view?u=u&v=1.16.1&c=c&"+query, nil)
		req.RemoteAddr = remoteIP + ":5000"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.TranscodeWhitelist = "127.0.0.1"
	cfg.TranscodeMode = config.TranscodeLossless
	cfg.TranscodeFormat = "opus"
	cfg.TranscodeBitRate = 128

	// N-P0-3: lossy source requesting format=ogg/wma/mpc (with or without timeOffset) must NOT fall through to FLAC.
	for _, fmtVal := range []string{"ogg", "wma", "mpc"} {
		rec := doHead(cfg, fmt.Sprintf("id=%d&format=%s", mp3ID, fmtVal), "127.0.0.1")
		if rec.Header().Get("Content-Type") == "audio/flac" {
			t.Fatalf("lossy mp3 with format=%s must not transcode to FLAC", fmtVal)
		}
		recOff := doHead(cfg, fmt.Sprintf("id=%d&format=%s&timeOffset=10", mp3ID, fmtVal), "127.0.0.1")
		if recOff.Header().Get("Content-Type") == "audio/flac" {
			t.Fatalf("lossy mp3 with format=%s&timeOffset=10 must not transcode to FLAC", fmtVal)
		}
	}

	// N-P0-4: m4a 320k CUE track on LAN stream-copies m4a (audio/mp4) and matches toChild.
	srvLAN, _ := NewServer(cfg, store, nil)
	m4aSong, _ := store.GetSongByID(m4aCueID)
	childM4A := srvLAN.toChild(*m4aSong, "", true)
	recM4A := doHead(cfg, fmt.Sprintf("id=%d", m4aCueID), "127.0.0.1")
	if childM4A.TranscodedSuffix != "m4a" || childM4A.TranscodedContentType != "audio/mp4" {
		t.Fatalf("m4a CUE toChild want m4a/audio/mp4, got %s/%s", childM4A.TranscodedSuffix, childM4A.TranscodedContentType)
	}
	if recM4A.Header().Get("Content-Type") != "audio/mp4" {
		t.Fatalf("m4a CUE stream on LAN want audio/mp4 stream-copy, got %s", recM4A.Header().Get("Content-Type"))
	}

	// N-P0-2: non-whitelisted mode=none lossless CUE advertises flac (not global opus) and streams flac.
	cfgNone := cfg
	cfgNone.TranscodeMode = config.TranscodeNone
	srvNone, _ := NewServer(cfgNone, store, nil)
	flacSong, _ := store.GetSongByID(flacCueID)
	childFlac := srvNone.toChild(*flacSong, "", false)
	recFlac := doHead(cfgNone, fmt.Sprintf("id=%d", flacCueID), "203.0.113.10")
	if childFlac.TranscodedSuffix != "flac" || childFlac.TranscodedContentType != "audio/flac" {
		t.Fatalf("mode=none lossless CUE toChild want flac/audio/flac, got %s/%s", childFlac.TranscodedSuffix, childFlac.TranscodedContentType)
	}
	if recFlac.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("mode=none lossless CUE stream want audio/flac, got %s", recFlac.Header().Get("Content-Type"))
	}
}
