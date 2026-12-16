package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
