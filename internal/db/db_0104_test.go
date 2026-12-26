package db

import (
	"path/filepath"
	"testing"
	"time"
)

func openTestStore0104(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	store, err := Open(filepath.Join(dir, "library.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store.SetMediaRoot("/music")
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func seedAlbumAndArtist0104(t *testing.T, store *Store, artistName, albumName, dirPath, coverHash string, year int) (int64, int64) {
	t.Helper()
	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	artID, err := UpsertArtist(tx, artistName)
	if err != nil {
		t.Fatalf("UpsertArtist: %v", err)
	}
	albID, err := UpsertAlbum(tx, AlbumRecord{
		ArtistID:   artID,
		Name:       albumName,
		ArtistName: artistName,
		DirPath:    dirPath,
		Year:       year,
		CoverHash:  coverHash,
	})
	if err != nil {
		t.Fatalf("UpsertAlbum: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return artID, albID
}

func seedSong0104(t *testing.T, store *Store, rec SongRecord) int64 {
	t.Helper()
	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	id, err := UpsertSong(tx, rec)
	if err != nil {
		t.Fatalf("UpsertSong: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return id
}

// N3-P2-1: resolveTrackUIDsToSongs must follow MBID -> FP -> path -> norm cascade,
// matching matchSong and batchLookupUserTracks even when a new song occupies an old path.
func TestResolveTrackUIDsPriorityMatchesMatchSong(t *testing.T) {
	store := openTestStore0104(t)
	artID, albID := seedAlbumAndArtist0104(t, store, "Artist A", "Album A", "/music/A", "hashA", 2020)

	origID := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/A/01.flac", Title: "Song A", Artist: "Artist A", Album: "Album A",
		Suffix: "flac", ContentType: "audio/flac", DurationSec: 200,
		ContentFP: "fp-A", MBID: "mbid-A",
	})
	if err := store.StarItems("alice", "song", []int64{origID}); err != nil {
		t.Fatalf("StarItems: %v", err)
	}
	pl, err := store.CreatePlaylist("alice", "Favs", []int64{origID})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}

	// Move Song A to a new path, and place a different Song B at Song A's old path.
	if _, err := store.DB.Exec(`DELETE FROM songs WHERE id = ?`, origID); err != nil {
		t.Fatalf("delete orig: %v", err)
	}
	movedAID := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/A/moved-01.flac", Title: "Song A", Artist: "Artist A", Album: "Album A",
		Suffix: "flac", ContentType: "audio/flac", DurationSec: 200,
		ContentFP: "fp-A", MBID: "mbid-A",
	})
	newBID := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/A/01.flac", Title: "Song B", Artist: "Artist A", Album: "Album A",
		Suffix: "flac", ContentType: "audio/flac", DurationSec: 180,
		ContentFP: "fp-B", MBID: "mbid-B",
	})

	// Playlist resolution (resolveTrackUIDsToSongs) must resolve to movedAID, not newBID.
	gotPl, err := store.GetPlaylist(pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if len(gotPl.Songs) != 1 || gotPl.Songs[0].ID != movedAID {
		t.Fatalf("expected playlist to resolve to movedAID=%d, got %+v", movedAID, gotPl.Songs)
	}

	// GetSongPrefsForIDs (batchLookupUserTracks) must also mark movedAID starred and NOT newBID.
	starred, _, _, err := store.GetSongPrefsForIDs("alice", []int64{movedAID, newBID})
	if err != nil {
		t.Fatalf("GetSongPrefsForIDs: %v", err)
	}
	if starred[movedAID] == "" {
		t.Fatalf("expected movedAID=%d to be starred", movedAID)
	}
	if starred[newBID] != "" {
		t.Fatalf("expected newBID=%d NOT to be starred", newBID)
	}
}

// N3-P2-2: CUE tracks must not collide even if legacy library.db rows carry a shared container MBID.
func TestCueTracksIsolatedFromContainerMBID(t *testing.T) {
	store := openTestStore0104(t)
	artID, albID := seedAlbumAndArtist0104(t, store, "Disc Artist", "Disc Album", "/music/Disc", "hashD", 2021)

	t1 := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/Disc/cd.flac", IsCueTrack: true, CueIndex: 1, TrackNo: 1,
		Title: "Track 1", Artist: "Disc Artist", Album: "Disc Album",
		Suffix: "flac", ContentType: "audio/flac", DurationSec: 180,
		ContentFP: "fp-cue-1", MBID: "shared-container-mbid",
	})
	t2 := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/Disc/cd.flac", IsCueTrack: true, CueIndex: 2, TrackNo: 2,
		Title: "Track 2", Artist: "Disc Artist", Album: "Disc Album",
		Suffix: "flac", ContentType: "audio/flac", DurationSec: 210,
		ContentFP: "fp-cue-2", MBID: "shared-container-mbid",
	})

	if err := store.StarItems("alice", "song", []int64{t1}); err != nil {
		t.Fatalf("StarItems t1: %v", err)
	}
	if err := store.SetRating("alice", "song", t2, 5); err != nil {
		t.Fatalf("SetRating t2: %v", err)
	}

	starred, ratings, _, err := store.GetSongPrefsForIDs("alice", []int64{t1, t2})
	if err != nil {
		t.Fatalf("GetSongPrefsForIDs: %v", err)
	}
	if starred[t1] == "" || starred[t2] != "" {
		t.Fatalf("expected only t1 starred, got t1=%q t2=%q", starred[t1], starred[t2])
	}
	if ratings[t1] != 0 || ratings[t2] != 5 {
		t.Fatalf("expected only t2 rated 5, got t1=%d t2=%d", ratings[t1], ratings[t2])
	}

	pl, err := store.CreatePlaylist("alice", "CuePL", []int64{t1, t2})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if len(pl.Songs) != 2 || pl.Songs[0].ID != t1 || pl.Songs[1].ID != t2 {
		t.Fatalf("expected playlist [t1, t2], got %+v", pl.Songs)
	}
}

// N3-P1-1, N3-P1-3, N3-P1-4: Stale/deleted UIDs are skipped cleanly without full-table fallback,
// and batched prefs / starred artists / cooccurring songs work accurately.
func TestStaleUIDsAndBatchedPrefs(t *testing.T) {
	store := openTestStore0104(t)
	artID, albID := seedAlbumAndArtist0104(t, store, "Keep Artist", "Keep Album", "/music/Keep", "hashKeep", 2022)
	delArtID, delAlbID := seedAlbumAndArtist0104(t, store, "Del Artist", "Del Album", "/music/Del", "hashDel", 2022)

	keepSong := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/Keep/01.mp3", Title: "Keep Song", Artist: "Keep Artist", Album: "Keep Album",
		Suffix: "mp3", ContentType: "audio/mpeg", DurationSec: 150, ContentFP: "fp-keep",
	})
	keepSong2 := seedSong0104(t, store, SongRecord{
		AlbumID: albID, ArtistID: artID,
		SourcePath: "/music/Keep/02.mp3", Title: "Keep Song 2", Artist: "Keep Artist", Album: "Keep Album",
		Suffix: "mp3", ContentType: "audio/mpeg", DurationSec: 160, ContentFP: "fp-keep2",
	})
	delSong := seedSong0104(t, store, SongRecord{
		AlbumID: delAlbID, ArtistID: delArtID,
		SourcePath: "/music/Del/01.mp3", Title: "Del Song", Artist: "Del Artist", Album: "Del Album",
		Suffix: "mp3", ContentType: "audio/mpeg", DurationSec: 140, ContentFP: "fp-del",
	})

	_ = store.StarItems("alice", "song", []int64{keepSong, delSong})
	_ = store.StarItems("alice", "album", []int64{albID, delAlbID})
	_ = store.StarItems("alice", "artist", []int64{artID, delArtID})
	pl, err := store.CreatePlaylist("alice", "Mixed", []int64{keepSong, keepSong2, delSong})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	_ = store.SavePlayQueue("alice", []int64{keepSong, delSong}, keepSong, 5000, "test")
	sgKeep, _ := store.GetSongByID(keepSong)
	sgDel, _ := store.GetSongByID(delSong)
	_ = store.RecordSongPlay("alice", *sgKeep, time.Now().UTC())
	_ = store.RecordSongPlay("alice", *sgDel, time.Now().UTC())

	// Delete the stale song, album, and artist from library.db.
	_, _ = store.DB.Exec(`DELETE FROM songs WHERE id = ?`, delSong)
	_, _ = store.DB.Exec(`DELETE FROM albums WHERE id = ?`, delAlbID)
	_, _ = store.DB.Exec(`DELETE FROM artists WHERE id = ?`, delArtID)

	gotPl, err := store.GetPlaylist(pl.ID)
	if err != nil || len(gotPl.Songs) != 2 {
		t.Fatalf("GetPlaylist with stale UID: got %d songs, err=%v", len(gotPl.Songs), err)
	}
	pq, err := store.GetPlayQueue("alice")
	if err != nil || pq == nil || len(pq.Songs) != 1 || pq.Songs[0].ID != keepSong {
		t.Fatalf("GetPlayQueue with stale UID: got %+v, err=%v", pq, err)
	}
	freq, err := store.ListFrequentAlbums("alice", 10, 0)
	if err != nil || len(freq) != 1 || freq[0].ID != albID {
		t.Fatalf("ListFrequentAlbums with stale UID: got %+v, err=%v", freq, err)
	}
	starredAlbs, err := store.ListStarredAlbums("alice", 10, 0)
	if err != nil || len(starredAlbs) != 1 || starredAlbs[0].ID != albID {
		t.Fatalf("ListStarredAlbums with stale UID: got %+v, err=%v", starredAlbs, err)
	}
	starredArts, err := store.ListStarredArtists("alice")
	if err != nil || len(starredArts) != 1 || starredArts[0].ID != artID {
		t.Fatalf("ListStarredArtists with stale UID: got %+v, err=%v", starredArts, err)
	}
	co, err := store.ListPlaylistCooccurringSongs("alice", sgKeep, 0, 10)
	if err != nil || len(co) != 1 || co[0].ID != keepSong2 {
		t.Fatalf("ListPlaylistCooccurringSongs: got %+v, err=%v", co, err)
	}

	// Empty-user short-circuit for GetSongPrefsForIDs / GetAlbumPrefsForIDs.
	st, rt, ps, err := store.GetSongPrefsForIDs("freshuser", []int64{keepSong})
	if err != nil || len(st) != 0 || len(rt) != 0 || len(ps) != 0 {
		t.Fatalf("freshuser song prefs should be empty, got %v %v %v err=%v", st, rt, ps, err)
	}
	ast, art, err := store.GetAlbumPrefsForIDs("freshuser", []int64{albID})
	if err != nil || len(ast) != 0 || len(art) != 0 {
		t.Fatalf("freshuser album prefs should be empty, got %v %v err=%v", ast, art, err)
	}
}
