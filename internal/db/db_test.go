package db

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentPoolPragmas(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	var wg sync.WaitGroup
	ready := make(chan struct{}, 3)
	release := make(chan struct{})
	errs := make(chan error, 3)

	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := store.DB.Conn(t.Context())
			if err != nil {
				errs <- err
				return
			}
			defer conn.Close()

			var fk, bt int
			var jm string
			if err := conn.QueryRowContext(t.Context(), "PRAGMA foreign_keys;").Scan(&fk); err != nil {
				errs <- err
				return
			}
			if err := conn.QueryRowContext(t.Context(), "PRAGMA busy_timeout;").Scan(&bt); err != nil {
				errs <- err
				return
			}
			if err := conn.QueryRowContext(t.Context(), "PRAGMA journal_mode;").Scan(&jm); err != nil {
				errs <- err
				return
			}
			if fk != 1 || bt != 5000 || jm != "wal" {
				t.Errorf("conn pragmas: fk=%d bt=%d jm=%q, want 1, 5000, wal", fk, bt, jm)
			}
			ready <- struct{}{}
			<-release
		}()
	}
	for i := 0; i < 3; i++ {
		<-ready
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("conn err: %v", err)
	}
}

func TestSearchEscapeLike(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	artID, err := UpsertArtist(tx, "100%_Artist")
	if err != nil {
		t.Fatalf("UpsertArtist: %v", err)
	}
	albID, err := UpsertAlbum(tx, AlbumRecord{
		ArtistID: artID, Name: "Best_100%", ArtistName: "100%_Artist", DirPath: "/m/a", CoverSourceType: "external",
	})
	if err != nil {
		t.Fatalf("UpsertAlbum: %v", err)
	}
	songID, err := UpsertSong(tx, SongRecord{
		AlbumID: albID, ArtistID: artID, SourcePath: "/m/a/1.flac", Title: "Live_100%", Artist: "100%_Artist",
		Album: "Best_100%", Suffix: "flac", ContentType: "audio/flac", DurationSec: 120,
	})
	if err != nil {
		t.Fatalf("UpsertSong: %v", err)
	}
	if _, err := PruneAndRecompute(tx, map[int64]struct{}{songID: {}}); err != nil {
		t.Fatalf("PruneAndRecompute: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// Literal % and _ must match without SQL ESCAPE error and must NOT match arbitrary strings.
	songs, err := store.SearchSongs("100%", 10, 0)
	if err != nil || len(songs) != 1 {
		t.Fatalf("SearchSongs('100%%'): got %d, err=%v", len(songs), err)
	}
	albums, err := store.SearchAlbums("Best_", 10, 0)
	if err != nil || len(albums) != 1 {
		t.Fatalf("SearchAlbums('Best_'): got %d, err=%v", len(albums), err)
	}
	artists, err := store.SearchArtists("100%_", 10, 0)
	if err != nil || len(artists) != 1 {
		t.Fatalf("SearchArtists('100%%_'): got %d, err=%v", len(artists), err)
	}
	// Wildcard '_' alone must NOT match a title that doesn't contain literal '_'.
	none, err := store.SearchSongs("LiveX100%", 10, 0)
	if err != nil || len(none) != 0 {
		t.Fatalf("SearchSongs('LiveX100%%'): got %d, err=%v", len(none), err)
	}
	types, err := store.LookupAlbumCoverTypes([]int64{albID})
	if err != nil || types[albID] != "external" {
		t.Fatalf("LookupAlbumCoverTypes: got %v, err=%v", types, err)
	}
}
