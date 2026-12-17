package db

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type AlbumRecord struct {
	ID              int64
	ArtistID        int64
	Name            string
	ArtistName      string
	DirPath         string
	Year            int
	Genre           string
	CoverSourceType string
	CoverSourcePath string
	CoverHash       string
	SongCount       int
	DurationSec     float64
	CreatedAt       string
}

type SongRecord struct {
	ID          int64
	AlbumID     int64
	ArtistID    int64
	SourcePath  string
	CueIndex    int
	TrackNo     int
	DiscNo      int
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Year        int
	Genre       string
	DurationSec float64
	StartSec    float64
	EndSec      sql.NullFloat64
	IsCueTrack  bool
	Suffix      string
	BitRate     int
	SampleRate  int
	Channels    int
	SizeBytes   int64
	ContentType string
	FileMtime   int64
	CreatedAt   string
	ContentFP   string
	MBID        string
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func UpsertArtist(tx *sql.Tx, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Unknown Artist"
	}
	now := nowISO()
	_, err := tx.Exec(`
		INSERT INTO artists (name, created_at, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET updated_at = excluded.updated_at
	`, name, now, now)
	if err != nil {
		return 0, fmt.Errorf("upsert artist %q: %w", name, err)
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM artists WHERE name = ?`, name).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

func UpsertAlbum(tx *sql.Tx, rec AlbumRecord) (int64, error) {
	name := strings.TrimSpace(rec.Name)
	if name == "" {
		name = "Unknown Album"
	}
	now := nowISO()
	_, err := tx.Exec(`
		INSERT INTO albums (
			artist_id, name, artist_name, dir_path, year, genre,
			cover_source_type, cover_source_path, cover_hash, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(dir_path, name) DO UPDATE SET
			artist_id         = excluded.artist_id,
			artist_name       = excluded.artist_name,
			year              = excluded.year,
			genre             = excluded.genre,
			cover_source_type = excluded.cover_source_type,
			cover_source_path = excluded.cover_source_path,
			cover_hash        = excluded.cover_hash,
			updated_at        = excluded.updated_at
	`, rec.ArtistID, name, rec.ArtistName, rec.DirPath, rec.Year, rec.Genre,
		rec.CoverSourceType, rec.CoverSourcePath, rec.CoverHash, now, now)
	if err != nil {
		return 0, fmt.Errorf("upsert album %q: %w", name, err)
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM albums WHERE dir_path = ? AND name = ?`, rec.DirPath, name).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

func UpsertSong(tx *sql.Tx, rec SongRecord) (int64, error) {
	now := nowISO()
	isCue := 0
	if rec.IsCueTrack {
		isCue = 1
	}
	_, err := tx.Exec(`
		INSERT INTO songs (
			album_id, artist_id, source_path, cue_index, track_no, disc_no,
			title, artist, album, album_artist, year, genre,
			duration_sec, start_sec, end_sec, is_cue_track,
			suffix, bit_rate, sample_rate, channels, size_bytes, content_type,
			file_mtime, content_fp, mbid, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_path, is_cue_track, cue_index) DO UPDATE SET
			album_id     = excluded.album_id,
			artist_id    = excluded.artist_id,
			track_no     = excluded.track_no,
			disc_no      = excluded.disc_no,
			title        = excluded.title,
			artist       = excluded.artist,
			album        = excluded.album,
			album_artist = excluded.album_artist,
			year         = excluded.year,
			genre        = excluded.genre,
			duration_sec = excluded.duration_sec,
			start_sec    = excluded.start_sec,
			end_sec      = excluded.end_sec,
			suffix       = excluded.suffix,
			bit_rate     = excluded.bit_rate,
			sample_rate  = excluded.sample_rate,
			channels     = excluded.channels,
			size_bytes   = excluded.size_bytes,
			content_type = excluded.content_type,
			file_mtime   = excluded.file_mtime,
			content_fp   = excluded.content_fp,
			mbid         = excluded.mbid,
			updated_at   = excluded.updated_at
	`, rec.AlbumID, rec.ArtistID, rec.SourcePath, rec.CueIndex, rec.TrackNo, rec.DiscNo,
		rec.Title, rec.Artist, rec.Album, rec.AlbumArtist, rec.Year, rec.Genre,
		rec.DurationSec, rec.StartSec, rec.EndSec, isCue,
		rec.Suffix, rec.BitRate, rec.SampleRate, rec.Channels, rec.SizeBytes, rec.ContentType,
		rec.FileMtime, rec.ContentFP, rec.MBID, now, now)
	if err != nil {
		return 0, fmt.Errorf("upsert song %q (%s#%d): %w", rec.Title, rec.SourcePath, rec.CueIndex, err)
	}
	var id int64
	if err := tx.QueryRow(
		`SELECT id FROM songs WHERE source_path = ? AND is_cue_track = ? AND cue_index = ?`,
		rec.SourcePath, isCue, rec.CueIndex,
	).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// PruneAndRecompute deletes songs not in seenSongIDs, removes orphaned albums/artists, and refreshes counts.
func PruneAndRecompute(tx *sql.Tx, seenSongIDs map[int64]struct{}) (deletedSongs int64, err error) {
	rows, err := tx.Query(`SELECT id FROM songs`)
	if err != nil {
		return 0, err
	}
	var toDelete []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		if _, ok := seenSongIDs[id]; !ok {
			toDelete = append(toDelete, id)
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	const chunkSize = 500
	for start := 0; start < len(toDelete); start += chunkSize {
		end := start + chunkSize
		if end > len(toDelete) {
			end = len(toDelete)
		}
		chunk := toDelete[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		res, err := tx.Exec(`DELETE FROM songs WHERE id IN (`+placeholders+`)`, args...)
		if err != nil {
			return deletedSongs, err
		}
		n, _ := res.RowsAffected()
		deletedSongs += n
	}

	// Remove orphaned albums (no songs left) using indexed NOT EXISTS
	if _, err := tx.Exec(`DELETE FROM albums WHERE NOT EXISTS (SELECT 1 FROM songs WHERE songs.album_id = albums.id)`); err != nil {
		return deletedSongs, err
	}
	// Remove orphaned artists (not referenced by any album or song) using indexed NOT EXISTS
	if _, err := tx.Exec(`
		DELETE FROM artists
		WHERE NOT EXISTS (SELECT 1 FROM albums WHERE albums.artist_id = artists.id)
		  AND NOT EXISTS (SELECT 1 FROM songs WHERE songs.artist_id = artists.id)
	`); err != nil {
		return deletedSongs, err
	}

	// Refresh album aggregates
	if _, err := tx.Exec(`
		UPDATE albums SET
			song_count = (SELECT COUNT(*) FROM songs WHERE songs.album_id = albums.id),
			duration_sec = COALESCE((SELECT SUM(duration_sec) FROM songs WHERE songs.album_id = albums.id), 0)
	`); err != nil {
		return deletedSongs, err
	}

	// Refresh artist album_count
	if _, err := tx.Exec(`
		UPDATE artists SET
			album_count = (SELECT COUNT(*) FROM albums WHERE albums.artist_id = artists.id)
	`); err != nil {
		return deletedSongs, err
	}

	return deletedSongs, nil
}

func (s *Store) ListAlbums() ([]AlbumRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
		FROM albums
		ORDER BY dir_path ASC, name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AlbumRecord
	for rows.Next() {
		var a AlbumRecord
		if err := rows.Scan(
			&a.ID, &a.ArtistID, &a.Name, &a.ArtistName, &a.DirPath, &a.Year, &a.Genre,
			&a.CoverSourceType, &a.CoverSourcePath, &a.CoverHash, &a.SongCount, &a.DurationSec, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListSongsByAlbum(albumID int64) ([]SongRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
		       title, artist, album, album_artist, year, genre,
		       duration_sec, start_sec, end_sec, is_cue_track,
		       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at, content_fp, mbid
		FROM songs
		WHERE album_id = ?
		ORDER BY disc_no ASC, track_no ASC, id ASC
	`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SongRecord
	for rows.Next() {
		var rec SongRecord
		var isCue int
		if err := rows.Scan(
			&rec.ID, &rec.AlbumID, &rec.ArtistID, &rec.SourcePath, &rec.CueIndex, &rec.TrackNo, &rec.DiscNo,
			&rec.Title, &rec.Artist, &rec.Album, &rec.AlbumArtist, &rec.Year, &rec.Genre,
			&rec.DurationSec, &rec.StartSec, &rec.EndSec, &isCue,
			&rec.Suffix, &rec.BitRate, &rec.SampleRate, &rec.Channels, &rec.SizeBytes, &rec.ContentType, &rec.FileMtime, &rec.CreatedAt, &rec.ContentFP, &rec.MBID,
		); err != nil {
			return nil, err
		}
		rec.IsCueTrack = isCue == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) TotalSongCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM songs`).Scan(&n)
	return n, err
}

func (s *Store) JournalMode() (string, error) {
	var mode string
	err := s.DB.QueryRow(`PRAGMA journal_mode;`).Scan(&mode)
	return mode, err
}
