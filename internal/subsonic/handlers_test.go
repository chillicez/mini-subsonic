package subsonic

import (
	"encoding/json"
	"encoding/xml"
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
