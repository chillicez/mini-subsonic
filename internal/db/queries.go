package db

import (
	"database/sql"
	"fmt"
	"strings"
)

type ArtistRecord struct {
	ID         int64
	Name       string
	AlbumCount int
}

type AlbumListOptions struct {
	Type     string
	Size     int
	Offset   int
	FromYear int
	ToYear   int
	Genre    string
}

func (s *Store) ListArtists() ([]ArtistRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, album_count
		FROM artists
		WHERE album_count > 0
		ORDER BY name COLLATE NOCASE ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ArtistRecord
	for rows.Next() {
		var a ArtistRecord
		if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetArtistByID(id int64) (*ArtistRecord, error) {
	var a ArtistRecord
	err := s.DB.QueryRow(`SELECT id, name, album_count FROM artists WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.AlbumCount)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) ListAlbumsByArtist(artistID int64) ([]AlbumRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
		FROM albums
		WHERE artist_id = ?
		ORDER BY year ASC, name COLLATE NOCASE ASC
	`, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanAlbums(rows)
}

func (s *Store) GetAlbumByID(id int64) (*AlbumRecord, error) {
	var a AlbumRecord
	err := s.DB.QueryRow(`
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
		FROM albums
		WHERE id = ?
	`, id).Scan(
		&a.ID, &a.ArtistID, &a.Name, &a.ArtistName, &a.DirPath, &a.Year, &a.Genre,
		&a.CoverSourceType, &a.CoverSourcePath, &a.CoverHash, &a.SongCount, &a.DurationSec, &a.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) ListAlbumsQuery(opt AlbumListOptions) ([]AlbumRecord, error) {
	if opt.Size <= 0 {
		opt.Size = 10
	}
	if opt.Size > 500 {
		opt.Size = 500
	}
	if opt.Offset < 0 {
		opt.Offset = 0
	}

	var where []string
	var args []any

	orderBy := "name COLLATE NOCASE ASC"
	switch strings.ToLower(opt.Type) {
	case "alphabeticalbyname":
		orderBy = "name COLLATE NOCASE ASC"
	case "alphabeticalbyartist":
		orderBy = "artist_name COLLATE NOCASE ASC, name COLLATE NOCASE ASC"
	case "newest", "recent":
		orderBy = "created_at DESC, id DESC"
	case "random":
		orderBy = "RANDOM()"
	case "byyear":
		if opt.FromYear > 0 && opt.ToYear > 0 {
			if opt.FromYear <= opt.ToYear {
				where = append(where, "year >= ? AND year <= ?")
				args = append(args, opt.FromYear, opt.ToYear)
				orderBy = "year ASC, name COLLATE NOCASE ASC"
			} else {
				where = append(where, "year >= ? AND year <= ?")
				args = append(args, opt.ToYear, opt.FromYear)
				orderBy = "year DESC, name COLLATE NOCASE ASC"
			}
		}
	case "starred":
		return nil, nil
	case "bygenre":
		if opt.Genre != "" {
			where = append(where, "LOWER(genre) = LOWER(?)")
			args = append(args, opt.Genre)
		}
	default:
		orderBy = "id ASC"
	}

	q := `
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
		FROM albums
	`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += fmt.Sprintf(" ORDER BY %s LIMIT ? OFFSET ?", orderBy)
	args = append(args, opt.Size, opt.Offset)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanAlbums(rows)
}

func (s *Store) GetSongByID(id int64) (*SongRecord, error) {
	var rec SongRecord
	var isCue int
	err := s.DB.QueryRow(`
		SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
		       title, artist, album, album_artist, year, genre,
		       duration_sec, start_sec, end_sec, is_cue_track,
		       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at
		FROM songs
		WHERE id = ?
	`, id).Scan(
		&rec.ID, &rec.AlbumID, &rec.ArtistID, &rec.SourcePath, &rec.CueIndex, &rec.TrackNo, &rec.DiscNo,
		&rec.Title, &rec.Artist, &rec.Album, &rec.AlbumArtist, &rec.Year, &rec.Genre,
		&rec.DurationSec, &rec.StartSec, &rec.EndSec, &isCue,
		&rec.Suffix, &rec.BitRate, &rec.SampleRate, &rec.Channels, &rec.SizeBytes, &rec.ContentType, &rec.FileMtime, &rec.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.IsCueTrack = isCue == 1
	return &rec, nil
}

func escapeLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func clampLimitOffset(limit, offset int) (int, int) {
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func (s *Store) SearchArtists(query string, limit, offset int) ([]ArtistRecord, error) {
	if limit <= 0 {
		return nil, nil
	}
	limit, offset = clampLimitOffset(limit, offset)
	like := escapeLike(query)
	rows, err := s.DB.Query(`
		SELECT id, name, album_count
		FROM artists
		WHERE album_count > 0 AND name LIKE ? ESCAPE '\' COLLATE NOCASE
		ORDER BY name COLLATE NOCASE ASC
		LIMIT ? OFFSET ?
	`, like, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ArtistRecord
	for rows.Next() {
		var a ArtistRecord
		if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SearchAlbums(query string, limit, offset int) ([]AlbumRecord, error) {
	if limit <= 0 {
		return nil, nil
	}
	limit, offset = clampLimitOffset(limit, offset)
	like := escapeLike(query)
	rows, err := s.DB.Query(`
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
		FROM albums
		WHERE name LIKE ? ESCAPE '\' COLLATE NOCASE OR artist_name LIKE ? ESCAPE '\' COLLATE NOCASE
		ORDER BY name COLLATE NOCASE ASC
		LIMIT ? OFFSET ?
	`, like, like, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlbums(rows)
}

func (s *Store) SearchSongs(query string, limit, offset int) ([]SongRecord, error) {
	if limit <= 0 {
		return nil, nil
	}
	limit, offset = clampLimitOffset(limit, offset)
	like := escapeLike(query)
	rows, err := s.DB.Query(`
		SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
		       title, artist, album, album_artist, year, genre,
		       duration_sec, start_sec, end_sec, is_cue_track,
		       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at
		FROM songs
		WHERE title LIKE ? ESCAPE '\' COLLATE NOCASE
		   OR artist LIKE ? ESCAPE '\' COLLATE NOCASE
		   OR album LIKE ? ESCAPE '\' COLLATE NOCASE
		ORDER BY album_id ASC, disc_no ASC, track_no ASC
		LIMIT ? OFFSET ?
	`, like, like, like, limit, offset)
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
			&rec.Suffix, &rec.BitRate, &rec.SampleRate, &rec.Channels, &rec.SizeBytes, &rec.ContentType, &rec.FileMtime, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		rec.IsCueTrack = isCue == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanAlbums(rows *sql.Rows) ([]AlbumRecord, error) {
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

type ExistingFileEntry struct {
	SourcePath string
	FileMtime  int64
	SizeBytes  int64
	SongIDs    []int64
}

// LoadExistingFiles returns a map of source_path -> existing mtime, size, and song IDs for incremental scanning.
func (s *Store) LoadExistingFiles() (map[string]*ExistingFileEntry, error) {
	rows, err := s.DB.Query(`SELECT id, source_path, file_mtime, size_bytes FROM songs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]*ExistingFileEntry)
	for rows.Next() {
		var id, mtime, size int64
		var path string
		if err := rows.Scan(&id, &path, &mtime, &size); err != nil {
			return nil, err
		}
		entry, ok := out[path]
		if !ok {
			entry = &ExistingFileEntry{
				SourcePath: path,
				FileMtime:  mtime,
				SizeBytes:  size,
			}
			out[path] = entry
		}
		entry.SongIDs = append(entry.SongIDs, id)
	}
	return out, rows.Err()
}

// LoadExternalCovers returns dir_path -> external cover path for albums whose cover
// comes from a cover.* / folder.* image, used to detect cover changes incrementally.
func (s *Store) LoadExternalCovers() (map[string]string, error) {
	rows, err := s.DB.Query(`SELECT dir_path, cover_source_path FROM albums WHERE cover_source_type = 'external'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var dir, path string
		if err := rows.Scan(&dir, &path); err != nil {
			return nil, err
		}
		out[dir] = path
	}
	return out, rows.Err()
}

func (s *Store) GetMeta(key string) (string, error) {
	var v string
	err := s.DB.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func SetMeta(tx *sql.Tx, key, value string) error {
	_, err := tx.Exec(`
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, value)
	return err
}

// LookupAlbumCoverTypes batch-fetches cover_source_type for a slice of album IDs in one query.
func (s *Store) LookupAlbumCoverTypes(ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	rows, err := s.DB.Query(`SELECT id, cover_source_type FROM albums WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var ct string
		if err := rows.Scan(&id, &ct); err != nil {
			return nil, err
		}
		out[id] = ct
	}
	return out, rows.Err()
}

type GenreRecord struct {
	Name       string
	SongCount  int
	AlbumCount int
}

func (s *Store) ListGenres() ([]GenreRecord, error) {
	rows, err := s.DB.Query(`
		SELECT genre, COUNT(*) AS song_count, COUNT(DISTINCT album_id) AS album_count
		FROM songs
		WHERE TRIM(genre) != ''
		GROUP BY genre COLLATE NOCASE
		ORDER BY genre COLLATE NOCASE ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GenreRecord
	for rows.Next() {
		var g GenreRecord
		if err := rows.Scan(&g.Name, &g.SongCount, &g.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) ListSongsByGenre(genre string, limit, offset int) ([]SongRecord, error) {
	if limit <= 0 {
		limit = 10
	}
	limit, offset = clampLimitOffset(limit, offset)
	rows, err := s.DB.Query(`
		SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
		       title, artist, album, album_artist, year, genre,
		       duration_sec, start_sec, end_sec, is_cue_track,
		       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at
		FROM songs
		WHERE LOWER(genre) = LOWER(?)
		ORDER BY album_id ASC, disc_no ASC, track_no ASC
		LIMIT ? OFFSET ?
	`, genre, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSongs(rows)
}

func (s *Store) ListRandomSongs(size int, genre string, fromYear, toYear int) ([]SongRecord, error) {
	if size <= 0 {
		size = 10
	}
	if size > 500 {
		size = 500
	}
	var where []string
	var args []any
	if genre != "" {
		where = append(where, "LOWER(genre) = LOWER(?)")
		args = append(args, genre)
	}
	if fromYear > 0 {
		where = append(where, "year >= ?")
		args = append(args, fromYear)
	}
	if toYear > 0 {
		where = append(where, "year <= ?")
		args = append(args, toYear)
	}
	q := `
		SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
		       title, artist, album, album_artist, year, genre,
		       duration_sec, start_sec, end_sec, is_cue_track,
		       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at
		FROM songs
	`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY RANDOM() LIMIT ?"
	args = append(args, size)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSongs(rows)
}

func scanSongs(rows *sql.Rows) ([]SongRecord, error) {
	var out []SongRecord
	for rows.Next() {
		var rec SongRecord
		var isCue int
		if err := rows.Scan(
			&rec.ID, &rec.AlbumID, &rec.ArtistID, &rec.SourcePath, &rec.CueIndex, &rec.TrackNo, &rec.DiscNo,
			&rec.Title, &rec.Artist, &rec.Album, &rec.AlbumArtist, &rec.Year, &rec.Genre,
			&rec.DurationSec, &rec.StartSec, &rec.EndSec, &isCue,
			&rec.Suffix, &rec.BitRate, &rec.SampleRate, &rec.Channels, &rec.SizeBytes, &rec.ContentType, &rec.FileMtime, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		rec.IsCueTrack = isCue == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}

// FindSongByArtistTitle looks up a song by case-insensitive title (and optional artist) for getLyrics.
func (s *Store) FindSongByArtistTitle(artist, title string) (*SongRecord, error) {
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	if title == "" {
		return nil, nil
	}
	var row *sql.Row
	if artist != "" {
		row = s.DB.QueryRow(`
			SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
			       title, artist, album, album_artist, year, genre,
			       duration_sec, start_sec, end_sec, is_cue_track,
			       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at
			FROM songs
			WHERE LOWER(title) = LOWER(?) AND LOWER(artist) = LOWER(?)
			LIMIT 1
		`, title, artist)
	} else {
		row = s.DB.QueryRow(`
			SELECT id, album_id, artist_id, source_path, cue_index, track_no, disc_no,
			       title, artist, album, album_artist, year, genre,
			       duration_sec, start_sec, end_sec, is_cue_track,
			       suffix, bit_rate, sample_rate, channels, size_bytes, content_type, file_mtime, created_at
			FROM songs
			WHERE LOWER(title) = LOWER(?)
			LIMIT 1
		`, title)
	}
	var rec SongRecord
	var isCue int
	err := row.Scan(
		&rec.ID, &rec.AlbumID, &rec.ArtistID, &rec.SourcePath, &rec.CueIndex, &rec.TrackNo, &rec.DiscNo,
		&rec.Title, &rec.Artist, &rec.Album, &rec.AlbumArtist, &rec.Year, &rec.Genre,
		&rec.DurationSec, &rec.StartSec, &rec.EndSec, &isCue,
		&rec.Suffix, &rec.BitRate, &rec.SampleRate, &rec.Channels, &rec.SizeBytes, &rec.ContentType, &rec.FileMtime, &rec.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.IsCueTrack = isCue == 1
	return &rec, nil
}

func (s *Store) GetAlbumByCoverHash(hash string) (*AlbumRecord, error) {
	var a AlbumRecord
	err := s.DB.QueryRow(`
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
		FROM albums
		WHERE cover_hash = ?
		LIMIT 1
	`, hash).Scan(
		&a.ID, &a.ArtistID, &a.Name, &a.ArtistName, &a.DirPath, &a.Year, &a.Genre,
		&a.CoverSourceType, &a.CoverSourcePath, &a.CoverHash, &a.SongCount, &a.DurationSec, &a.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// LookupAlbumCoverIDs batch-fetches coverArt IDs (cv-<hash>, or al-<id> fallback) for album IDs.
func (s *Store) LookupAlbumCoverIDs(ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	rows, err := s.DB.Query(`SELECT id, cover_source_type, cover_hash FROM albums WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var ct, ch string
		if err := rows.Scan(&id, &ct, &ch); err != nil {
			return nil, err
		}
		if ct != "" && ct != "none" {
			if ch != "" {
				out[id] = "cv-" + ch
			} else {
				out[id] = fmt.Sprintf("al-%d", id)
			}
		}
	}
	return out, rows.Err()
}

type BookmarkRecord struct {
	Username   string
	SongID     int64
	PositionMs int64
	Comment    string
	CreatedAt  string
	ChangedAt  string
	Song       SongRecord
}

func (s *Store) UpsertBookmark(username string, songID, positionMs int64, comment string) error {
	now := nowISO()
	_, err := s.DB.Exec(`
		INSERT INTO bookmarks (username, song_id, position_ms, comment, created_at, changed_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(username, song_id) DO UPDATE SET
			position_ms = excluded.position_ms,
			comment     = excluded.comment,
			changed_at  = excluded.changed_at
	`, username, songID, positionMs, comment, now, now)
	return err
}

func (s *Store) DeleteBookmark(username string, songID int64) error {
	_, err := s.DB.Exec(`DELETE FROM bookmarks WHERE username = ? AND song_id = ?`, username, songID)
	return err
}

func (s *Store) ListBookmarks(username string) ([]BookmarkRecord, error) {
	rows, err := s.DB.Query(`
		SELECT b.username, b.song_id, b.position_ms, b.comment, b.created_at, b.changed_at,
		       s.id, s.album_id, s.artist_id, s.source_path, s.cue_index, s.track_no, s.disc_no,
		       s.title, s.artist, s.album, s.album_artist, s.year, s.genre,
		       s.duration_sec, s.start_sec, s.end_sec, s.is_cue_track,
		       s.suffix, s.bit_rate, s.sample_rate, s.channels, s.size_bytes, s.content_type, s.file_mtime, s.created_at
		FROM bookmarks b
		JOIN songs s ON s.id = b.song_id
		WHERE b.username = ?
		ORDER BY b.changed_at DESC
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BookmarkRecord
	for rows.Next() {
		var bm BookmarkRecord
		var isCue int
		if err := rows.Scan(
			&bm.Username, &bm.SongID, &bm.PositionMs, &bm.Comment, &bm.CreatedAt, &bm.ChangedAt,
			&bm.Song.ID, &bm.Song.AlbumID, &bm.Song.ArtistID, &bm.Song.SourcePath, &bm.Song.CueIndex, &bm.Song.TrackNo, &bm.Song.DiscNo,
			&bm.Song.Title, &bm.Song.Artist, &bm.Song.Album, &bm.Song.AlbumArtist, &bm.Song.Year, &bm.Song.Genre,
			&bm.Song.DurationSec, &bm.Song.StartSec, &bm.Song.EndSec, &isCue,
			&bm.Song.Suffix, &bm.Song.BitRate, &bm.Song.SampleRate, &bm.Song.Channels, &bm.Song.SizeBytes, &bm.Song.ContentType, &bm.Song.FileMtime, &bm.Song.CreatedAt,
		); err != nil {
			return nil, err
		}
		bm.Song.IsCueTrack = isCue == 1
		out = append(out, bm)
	}
	return out, rows.Err()
}
