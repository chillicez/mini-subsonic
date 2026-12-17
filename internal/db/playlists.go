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
	if err := rows.Err(); err != nil || len(out) == 0 {
		return nil, err
	}

	_, uidToSong, err := s.resolveLibraryTracks()
	if err != nil {
		return nil, err
	}

	for i := range out {
		uids, err := s.loadPlaylistTrackUIDs(out[i].ID)
		if err != nil {
			return nil, err
		}
		for _, uid := range uids {
			if sg, ok := uidToSong[uid]; ok {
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

	uids, err := s.loadPlaylistTrackUIDs(r.ID)
	if err != nil {
		return nil, err
	}
	if len(uids) > 0 {
		_, uidToSong, err := s.resolveLibraryTracks()
		if err != nil {
			return nil, err
		}
		r.Songs = make([]SongRecord, 0, len(uids))
		for _, uid := range uids {
			if sg, ok := uidToSong[uid]; ok {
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
	uids, err := s.resolveSongIDsToUIDs(songIDs)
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
	if err := insertPlaylistUIDsTx(tx, plID, uids); err != nil {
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
	uids, err := s.resolveSongIDsToUIDs(songIDs)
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
	if _, err := tx.Exec(`DELETE FROM playlist_songs_v2 WHERE playlist_id = ?`, id); err != nil {
		return nil, err
	}
	if err := insertPlaylistUIDsTx(tx, id, uids); err != nil {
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

	curUIDs, err := s.loadPlaylistTrackUIDs(id)
	if err != nil {
		return false, err
	}
	addUIDs, err := s.resolveSongIDsToUIDs(addSongIDs)
	if err != nil {
		return false, err
	}

	removeSet := make(map[int]bool, len(removeIndices))
	for _, idx := range removeIndices {
		if idx >= 0 {
			removeSet[idx] = true
		}
	}

	nextUIDs := make([]string, 0, len(curUIDs)+len(addUIDs))
	for idx, uid := range curUIDs {
		if !removeSet[idx] {
			nextUIDs = append(nextUIDs, uid)
		}
	}
	nextUIDs = append(nextUIDs, addUIDs...)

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
	if len(removeIndices) > 0 || len(addUIDs) > 0 {
		if _, err := tx.Exec(`DELETE FROM playlist_songs_v2 WHERE playlist_id = ?`, id); err != nil {
			return false, err
		}
		if err := insertPlaylistUIDsTx(tx, id, nextUIDs); err != nil {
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

func (s *Store) loadPlaylistTrackUIDs(playlistID int64) ([]string, error) {
	rows, err := s.UserDB.Query(`
		SELECT track_uid FROM playlist_songs_v2 WHERE playlist_id = ? ORDER BY position ASC
	`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

func (s *Store) resolveSongIDsToUIDs(songIDs []int64) ([]string, error) {
	if len(songIDs) == 0 {
		return nil, nil
	}
	idx, err := s.loadUserTrackIndex()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(songIDs))
	for _, id := range songIDs {
		sg, err := s.GetSongByID(id)
		if err != nil {
			return nil, err
		}
		if sg == nil {
			continue
		}
		uid, err := s.resolveTrackUIDWithIndex(idx, *sg, true)
		if err != nil {
			return nil, err
		}
		if uid != "" {
			out = append(out, uid)
		}
	}
	return out, nil
}

func insertPlaylistUIDsTx(tx *sql.Tx, playlistID int64, uids []string) error {
	if len(uids) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO playlist_songs_v2 (playlist_id, position, track_uid) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for pos, uid := range uids {
		if _, err := stmt.Exec(playlistID, pos, uid); err != nil {
			return err
		}
	}
	return nil
}
