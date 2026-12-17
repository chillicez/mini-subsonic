package db

import (
	"database/sql"
	"time"
)

type PlaylistRecord struct {
	ID           int64
	Username     string
	Name         string
	Comment      string
	Public       bool
	CreatedAt    string
	ChangedAt    string
	SongCount    int
	DurationSec  float64
	CoverAlbumID int64
	Songs        []SongRecord
}

type playlistSongEntry struct {
	songKey string
	title   string
	album   string
	artist  string
	year    int
}

func (s *Store) ListPlaylists(username string) ([]PlaylistRecord, error) {
	rows, err := s.UserDB.Query(`
		SELECT id, username, name, comment, is_public, created_at, changed_at
		FROM playlists
		WHERE username = ? OR is_public = 1
		ORDER BY changed_at DESC, id DESC
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PlaylistRecord
	for rows.Next() {
		var r PlaylistRecord
		var pub int
		if err := rows.Scan(&r.ID, &r.Username, &r.Name, &r.Comment, &pub, &r.CreatedAt, &r.ChangedAt); err != nil {
			return nil, err
		}
		r.Public = pub != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}

	songByKey, err := s.loadSongIndexByMetaKey()
	if err != nil {
		return nil, err
	}

	for i := range out {
		entries, err := s.loadPlaylistSongKeys(out[i].ID)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if sg, ok := songByKey[e.songKey]; ok {
				if out[i].CoverAlbumID == 0 {
					out[i].CoverAlbumID = sg.AlbumID
				}
				out[i].SongCount++
				out[i].DurationSec += sg.DurationSec
			}
		}
	}
	return out, nil
}

func (s *Store) GetPlaylist(id int64) (*PlaylistRecord, error) {
	var r PlaylistRecord
	var pub int
	err := s.UserDB.QueryRow(`
		SELECT id, username, name, comment, is_public, created_at, changed_at
		FROM playlists
		WHERE id = ?
	`, id).Scan(&r.ID, &r.Username, &r.Name, &r.Comment, &pub, &r.CreatedAt, &r.ChangedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Public = pub != 0

	entries, err := s.loadPlaylistSongKeys(r.ID)
	if err != nil {
		return nil, err
	}
	if len(entries) > 0 {
		songByKey, err := s.loadSongIndexByMetaKey()
		if err != nil {
			return nil, err
		}
		r.Songs = make([]SongRecord, 0, len(entries))
		for _, e := range entries {
			if sg, ok := songByKey[e.songKey]; ok {
				if r.CoverAlbumID == 0 {
					r.CoverAlbumID = sg.AlbumID
				}
				r.Songs = append(r.Songs, sg)
				r.SongCount++
				r.DurationSec += sg.DurationSec
			}
		}
	}
	return &r, nil
}

func (s *Store) CreatePlaylist(username, name string, songIDs []int64) (*PlaylistRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	entries, err := s.resolveSongEntries(songIDs)
	if err != nil {
		return nil, err
	}

	tx, err := s.UserDB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`
		INSERT INTO playlists (username, name, comment, is_public, created_at, changed_at)
		VALUES (?, ?, '', 0, ?, ?)
	`, username, name, now, now)
	if err != nil {
		return nil, err
	}
	plID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := insertPlaylistEntriesTx(tx, plID, entries); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetPlaylist(plID)
}

func (s *Store) ReplacePlaylistSongs(id int64, name string, songIDs []int64) (*PlaylistRecord, error) {
	existing, err := s.GetPlaylist(id)
	if err != nil || existing == nil {
		return nil, err
	}
	entries, err := s.resolveSongEntries(songIDs)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if name == "" {
		name = existing.Name
	}

	tx, err := s.UserDB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE playlists SET name = ?, changed_at = ? WHERE id = ?`, name, now, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_songs WHERE playlist_id = ?`, id); err != nil {
		return nil, err
	}
	if err := insertPlaylistEntriesTx(tx, id, entries); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetPlaylist(id)
}

func (s *Store) UpdatePlaylist(id int64, name, comment *string, public *bool, addSongIDs []int64, removeIndices []int) (bool, error) {
	existing, err := s.GetPlaylist(id)
	if err != nil {
		return false, err
	}
	if existing == nil {
		return false, nil
	}

	newName := existing.Name
	if name != nil {
		newName = *name
	}
	newComment := existing.Comment
	if comment != nil {
		newComment = *comment
	}
	newPublic := existing.Public
	if public != nil {
		newPublic = *public
	}

	curEntries, err := s.loadPlaylistSongKeys(id)
	if err != nil {
		return false, err
	}
	addEntries, err := s.resolveSongEntries(addSongIDs)
	if err != nil {
		return false, err
	}

	// Build remove index set (0-based into current visible/stored order).
	removeSet := make(map[int]bool, len(removeIndices))
	for _, idx := range removeIndices {
		if idx >= 0 {
			removeSet[idx] = true
		}
	}

	nextEntries := make([]playlistSongEntry, 0, len(curEntries)+len(addEntries))
	for idx, e := range curEntries {
		if !removeSet[idx] {
			nextEntries = append(nextEntries, e)
		}
	}
	nextEntries = append(nextEntries, addEntries...)

	now := time.Now().UTC().Format(time.RFC3339)
	pubInt := 0
	if newPublic {
		pubInt = 1
	}

	tx, err := s.UserDB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		UPDATE playlists SET name = ?, comment = ?, is_public = ?, changed_at = ?
		WHERE id = ?
	`, newName, newComment, pubInt, now, id); err != nil {
		return false, err
	}
	if len(removeIndices) > 0 || len(addEntries) > 0 {
		if _, err := tx.Exec(`DELETE FROM playlist_songs WHERE playlist_id = ?`, id); err != nil {
			return false, err
		}
		if err := insertPlaylistEntriesTx(tx, id, nextEntries); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) DeletePlaylist(id int64) error {
	_, err := s.UserDB.Exec(`DELETE FROM playlists WHERE id = ?`, id)
	return err
}

func (s *Store) loadPlaylistSongKeys(playlistID int64) ([]playlistSongEntry, error) {
	rows, err := s.UserDB.Query(`
		SELECT song_key, title, album, artist, year
		FROM playlist_songs
		WHERE playlist_id = ?
		ORDER BY position ASC
	`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []playlistSongEntry
	for rows.Next() {
		var e playlistSongEntry
		if err := rows.Scan(&e.songKey, &e.title, &e.album, &e.artist, &e.year); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) resolveSongEntries(songIDs []int64) ([]playlistSongEntry, error) {
	if len(songIDs) == 0 {
		return nil, nil
	}
	out := make([]playlistSongEntry, 0, len(songIDs))
	for _, id := range songIDs {
		sg, err := s.GetSongByID(id)
		if err != nil {
			return nil, err
		}
		if sg == nil {
			continue
		}
		out = append(out, playlistSongEntry{
			songKey: SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year),
			title:   sg.Title,
			album:   sg.Album,
			artist:  sg.Artist,
			year:    sg.Year,
		})
	}
	return out, nil
}

func insertPlaylistEntriesTx(tx *sql.Tx, playlistID int64, entries []playlistSongEntry) error {
	if len(entries) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`
		INSERT INTO playlist_songs (playlist_id, position, song_key, title, album, artist, year)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for pos, e := range entries {
		if _, err := stmt.Exec(playlistID, pos, e.songKey, e.title, e.album, e.artist, e.year); err != nil {
			return err
		}
	}
	return nil
}
