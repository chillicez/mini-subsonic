package subsonic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
)

func TestGetSimilarSongsAndSimilarSongs2(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "music")

	store, err := db.OpenWithUserDB(filepath.Join(tmp, "library.db"), filepath.Join(tmp, "user.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Default()
	cfg.MediaRoot = mediaRoot
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.LyricsCacheDir = filepath.Join(tmp, "lyrics")

	seedTestUsers(t, store, "admin", "alice", "bob", "blazar", "u", "user")
	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	arA, _ := db.UpsertArtist(tx, "ArtistA")
	arB, _ := db.UpsertArtist(tx, "ArtistB")
	arC, _ := db.UpsertArtist(tx, "ArtistC")
	arOther, _ := db.UpsertArtist(tx, "ClassicalEnsemble")

	albA1, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: arA, Name: "JPop Alb 1", ArtistName: "ArtistA", DirPath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb1"), Year: 2022, Genre: "J-Pop", SongCount: 5})
	albA2, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: arA, Name: "JPop Alb 2", ArtistName: "ArtistA", DirPath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb2"), Year: 2023, Genre: "J-Pop", SongCount: 4})
	albB1, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: arB, Name: "Neighbor Alb", ArtistName: "ArtistB", DirPath: filepath.Join(mediaRoot, "JPop", "ArtistB", "Alb1"), Year: 2022, Genre: "J-Pop", SongCount: 4})
	albC1, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: arC, Name: "Playlist Friend Alb", ArtistName: "ArtistC", DirPath: filepath.Join(mediaRoot, "Rock", "ArtistC", "Alb1"), Year: 2021, Genre: "J-Rock", SongCount: 2})
	albOther, _ := db.UpsertAlbum(tx, db.AlbumRecord{ArtistID: arOther, Name: "Symphony", ArtistName: "ClassicalEnsemble", DirPath: filepath.Join(mediaRoot, "Classical", "Sym"), Year: 1980, Genre: "Classical", SongCount: 3})

	// Seed song + noisy variants in albA1
	seedID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albA1, ArtistID: arA, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb1", "01.flac"), Title: "Starlight", Artist: "ArtistA", Album: "JPop Alb 1", Year: 2022, Genre: "J-Pop", DurationSec: 240, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_seed"})
	liveVarID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albA1, ArtistID: arA, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb1", "02.flac"), Title: "Starlight (Live Edit)", Artist: "ArtistA", Album: "JPop Alb 1", Year: 2022, Genre: "J-Pop", DurationSec: 245, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_livevar"})
	offVocalID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albA1, ArtistID: arA, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb1", "03.flac"), Title: "Another Song (Off Vocal)", Artist: "ArtistA", Album: "JPop Alb 1", Year: 2022, Genre: "J-Pop", DurationSec: 240, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_offvocal"})
	skitID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albA1, ArtistID: arA, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb1", "04.flac"), Title: "Short Intro", Artist: "ArtistA", Album: "JPop Alb 1", Year: 2022, Genre: "J-Pop", DurationSec: 20, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_skit"})
	hatedID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albA1, ArtistID: arA, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb1", "05.flac"), Title: "Hated Track", Artist: "ArtistA", Album: "JPop Alb 1", Year: 2022, Genre: "J-Pop", DurationSec: 230, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_hated"})

	// Good candidates across ArtistA (Alb2), ArtistB (same JPop dir + genre), ArtistC (playlist co-occurrence)
	for i := 1; i <= 4; i++ {
		_, _ = db.UpsertSong(tx, db.SongRecord{AlbumID: albA2, ArtistID: arA, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistA", "Alb2", fmt.Sprintf("%02d.flac", i)), Title: fmt.Sprintf("A2 Track %d", i), Artist: "ArtistA", Album: "JPop Alb 2", Year: 2023, Genre: "J-Pop", DurationSec: 220, Suffix: "flac", ContentType: "audio/flac", ContentFP: fmt.Sprintf("fp_a2_%d", i)})
	}
	for i := 1; i <= 4; i++ {
		_, _ = db.UpsertSong(tx, db.SongRecord{AlbumID: albB1, ArtistID: arB, SourcePath: filepath.Join(mediaRoot, "JPop", "ArtistB", "Alb1", fmt.Sprintf("%02d.flac", i)), Title: fmt.Sprintf("B1 Track %d", i), Artist: "ArtistB", Album: "Neighbor Alb", Year: 2022, Genre: "J-Pop", DurationSec: 235, Suffix: "flac", ContentType: "audio/flac", ContentFP: fmt.Sprintf("fp_b1_%d", i)})
	}
	plFriendID, _ := db.UpsertSong(tx, db.SongRecord{AlbumID: albC1, ArtistID: arC, SourcePath: filepath.Join(mediaRoot, "Rock", "ArtistC", "Alb1", "01.flac"), Title: "Playlist Soulmate", Artist: "ArtistC", Album: "Playlist Friend Alb", Year: 2021, Genre: "J-Rock", DurationSec: 250, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_pl_friend"})
	for i := 1; i <= 3; i++ {
		_, _ = db.UpsertSong(tx, db.SongRecord{AlbumID: albOther, ArtistID: arOther, SourcePath: filepath.Join(mediaRoot, "Classical", "Sym", fmt.Sprintf("%02d.flac", i)), Title: fmt.Sprintf("Movement %d", i), Artist: "ClassicalEnsemble", Album: "Symphony", Year: 1980, Genre: "Classical", DurationSec: 600, Suffix: "flac", ContentType: "audio/flac", ContentFP: fmt.Sprintf("fp_cls_%d", i)})
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Rate hatedID = 1 star (must be excluded), and put seedID + plFriendID in the same playlist.
	if err := store.SetRating("admin", "song", hatedID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePlaylist("admin", "Night Mix", []int64{seedID, plFriendID}); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()

	// 1. Test /rest/getSimilarSongs (Song Radio)
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getSimilarSongs.view?u=admin&v=1.16.1&c=test&f=json&id=%d&count=10", seedID), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("getSimilarSongs status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out1 map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out1); err != nil {
		t.Fatal(err)
	}
	sim1 := out1["subsonic-response"].(map[string]any)["similarSongs"].(map[string]any)
	rawSongs1 := sim1["song"].([]any)
	if len(rawSongs1) == 0 {
		t.Fatalf("expected non-empty similarSongs")
	}

	forbidden := map[string]string{
		fmt.Sprintf("%d", seedID):     "seed itself",
		fmt.Sprintf("%d", liveVarID):  "same-title live variant",
		fmt.Sprintf("%d", offVocalID): "off-vocal track",
		fmt.Sprintf("%d", skitID):     "short skit <45s",
		fmt.Sprintf("%d", hatedID):    "1-star low-rated track",
	}
	foundPlaylistFriend := false
	foundNeighborB := false
	for _, item := range rawSongs1 {
		m := item.(map[string]any)
		idStr := m["id"].(string)
		if reason, bad := forbidden[idStr]; bad {
			t.Fatalf("similarSongs must exclude %s (id=%s), got title=%v", reason, idStr, m["title"])
		}
		if idStr == fmt.Sprintf("%d", plFriendID) {
			foundPlaylistFriend = true
		}
		if m["artist"] == "ArtistB" {
			foundNeighborB = true
		}
	}
	if !foundPlaylistFriend {
		t.Fatalf("expected playlist co-occurring track (id=%d) in similarSongs", plFriendID)
	}
	if !foundNeighborB {
		t.Fatalf("expected same-genre/same-dir neighbor ArtistB in similarSongs")
	}

	// 2. Test /rest/getSimilarSongs2 (ID3 Artist Radio)
	req2 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getSimilarSongs2.view?u=admin&v=1.16.1&c=test&f=json&id=%d&count=10", arA), nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("getSimilarSongs2 status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var out2 map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &out2); err != nil {
		t.Fatal(err)
	}
	sim2 := out2["subsonic-response"].(map[string]any)["similarSongs2"].(map[string]any)
	rawSongs2 := sim2["song"].([]any)
	if len(rawSongs2) == 0 {
		t.Fatalf("expected non-empty similarSongs2 for artist radio")
	}

	// 3. Test unknown ID returns empty OK list cleanly
	req3 := httptest.NewRequest(http.MethodGet, "/rest/getSimilarSongs.view?u=admin&v=1.16.1&c=test&f=json&id=999999&count=10", nil)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 for unknown id, got %d", rec3.Code)
	}

	// 4. Compilation-only artist (no album owned directly by this artist) in getSimilarSongs2
	tx2, _ := store.DB.Begin()
	arVA, _ := db.UpsertArtist(tx2, "Various Artists")
	arGuest, _ := db.UpsertArtist(tx2, "ChromatoneGuest")
	arTrancePeer, _ := db.UpsertArtist(tx2, "TrancePeer")
	albComp, _ := db.UpsertAlbum(tx2, db.AlbumRecord{ArtistID: arVA, Name: "Trance Comp", ArtistName: "Various Artists", DirPath: filepath.Join(mediaRoot, "VGM", "TranceComp"), Year: 2004, Genre: "Trance", SongCount: 3})
	_, _ = db.UpsertSong(tx2, db.SongRecord{AlbumID: albComp, ArtistID: arGuest, SourcePath: filepath.Join(mediaRoot, "VGM", "TranceComp", "01.flac"), Title: "Cryonic", Artist: "ChromatoneGuest", Album: "Trance Comp", AlbumArtist: "Various Artists", Year: 2004, Genre: "Trance", DurationSec: 300, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_comp_1"})
	_, _ = db.UpsertSong(tx2, db.SongRecord{AlbumID: albComp, ArtistID: arTrancePeer, SourcePath: filepath.Join(mediaRoot, "VGM", "TranceComp", "02.flac"), Title: "Peer Trance 1", Artist: "TrancePeer", Album: "Trance Comp", AlbumArtist: "Various Artists", Year: 2004, Genre: "Trance", DurationSec: 310, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_comp_2"})
	_, _ = db.UpsertSong(tx2, db.SongRecord{AlbumID: albComp, ArtistID: arTrancePeer, SourcePath: filepath.Join(mediaRoot, "VGM", "TranceComp", "03.flac"), Title: "Peer Trance 2", Artist: "TrancePeer", Album: "Trance Comp", AlbumArtist: "Various Artists", Year: 2004, Genre: "Trance", DurationSec: 320, Suffix: "flac", ContentType: "audio/flac", ContentFP: "fp_comp_3"})
	_ = tx2.Commit()

	req4 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rest/getSimilarSongs2.view?u=admin&v=1.16.1&c=test&f=json&id=%d&count=5", arGuest), nil)
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, req4)
	var out4 map[string]any
	_ = json.Unmarshal(rec4.Body.Bytes(), &out4)
	rawSongs4 := out4["subsonic-response"].(map[string]any)["similarSongs2"].(map[string]any)["song"].([]any)
	foundTrancePeer := false
	for _, item := range rawSongs4 {
		if item.(map[string]any)["artist"] == "TrancePeer" {
			foundTrancePeer = true
		}
	}
	if !foundTrancePeer {
		t.Fatalf("expected compilation-only artist radio to find TrancePeer, got %+v", rawSongs4)
	}
}
