package db

import (
	"fmt"
	"strings"
)

const similarSongCols = `
	s.id, s.album_id, s.artist_id, s.source_path, s.cue_index,
	s.track_no, s.disc_no, s.title, s.artist, s.album, s.album_artist,
	s.year, s.genre, s.duration_sec, s.start_sec, s.end_sec,
	s.is_cue_track, s.suffix, s.bit_rate, s.sample_rate, s.channels,
	s.size_bytes, s.content_type, s.file_mtime, s.created_at, s.content_fp, s.mbid`

// GetMaxSongID returns the maximum song ID in library.db in O(log N) via primary key.
func (s *Store) GetMaxSongID() (int64, error) {
	var maxID int64
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM songs`).Scan(&maxID); err != nil {
		return 0, err
	}
	return maxID, nil
}

// ListSongsByArtistPivot returns up to limit songs for artistID (and optional matching album_artist)
// using a random ID pivot for fast O(log N + K) indexed recall.
func (s *Store) ListSongsByArtistPivot(artistID int64, albumArtist string, pivotID int64, limit int) ([]SongRecord, error) {
	if limit <= 0 {
		return nil, nil
	}
	queryPart := func(op string, lim int) ([]SongRecord, error) {
		rows, err := s.DB.Query(`
			SELECT `+similarSongCols+`
			FROM songs s
			WHERE s.artist_id = ? AND s.id `+op+` ?
			ORDER BY s.id ASC
			LIMIT ?
		`, artistID, pivotID, lim)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanSongs(rows)
	}

	out, err := queryPart(">=", limit)
	if err != nil {
		return nil, err
	}
	if len(out) < limit && pivotID > 0 {
		more, err := queryPart("<", limit-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}

	// Optional collaborator / circle recall via album_artist when room remains.
	aa := strings.TrimSpace(albumArtist)
	if aa != "" && len(out) < limit && !strings.EqualFold(aa, "Various Artists") {
		remain := limit - len(out)
		rows, err := s.DB.Query(`
			SELECT `+similarSongCols+`
			FROM songs s
			WHERE s.artist_id != ? AND s.album_artist = ? COLLATE NOCASE AND s.id >= ?
			ORDER BY s.id ASC
			LIMIT ?
		`, artistID, aa, pivotID, remain)
		if err == nil {
			extra, _ := scanSongs(rows)
			_ = rows.Close()
			out = append(out, extra...)
			if len(extra) < remain && pivotID > 0 {
				rows2, err2 := s.DB.Query(`
					SELECT `+similarSongCols+`
					FROM songs s
					WHERE s.artist_id != ? AND s.album_artist = ? COLLATE NOCASE AND s.id < ?
					ORDER BY s.id ASC
					LIMIT ?
				`, artistID, aa, pivotID, remain-len(extra))
				if err2 == nil {
					extra2, _ := scanSongs(rows2)
					_ = rows2.Close()
					out = append(out, extra2...)
				}
			}
		}
	}
	return out, nil
}

// ListSongsByDirPrefixPivot returns up to limit songs whose album dir_path equals dirPrefix
// or lies under dirPrefix+"/", using the albums(dir_path, name) B-tree prefix range and an ID pivot.
func (s *Store) ListSongsByDirPrefixPivot(dirPrefix string, pivotID int64, limit int) ([]SongRecord, error) {
	dirPrefix = strings.TrimRight(strings.TrimSpace(dirPrefix), "/")
	if dirPrefix == "" || limit <= 0 {
		return nil, nil
	}
	slashPrefix := dirPrefix + "/"
	// ASCII '/' is 47; '0' is 48, so [dirPrefix+"/", dirPrefix+"0") matches all strict subpaths.
	slashEnd := dirPrefix + "0"

	queryPart := func(op string, lim int) ([]SongRecord, error) {
		rows, err := s.DB.Query(`
			SELECT `+similarSongCols+`
			FROM songs s
			JOIN albums a ON a.id = s.album_id
			WHERE (a.dir_path = ? OR (a.dir_path >= ? AND a.dir_path < ?))
			  AND s.id `+op+` ?
			ORDER BY s.id ASC
			LIMIT ?
		`, dirPrefix, slashPrefix, slashEnd, pivotID, lim)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanSongs(rows)
	}

	out, err := queryPart(">=", limit)
	if err != nil {
		return nil, err
	}
	if len(out) < limit && pivotID > 0 {
		more, err := queryPart("<", limit-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

// ListSongsByGenrePivot returns up to limit songs matching genre (case-insensitive)
// using idx_songs_genre_id and an ID pivot (no ORDER BY RANDOM() full scan).
func (s *Store) ListSongsByGenrePivot(genre string, pivotID int64, limit int) ([]SongRecord, error) {
	genre = strings.TrimSpace(genre)
	if genre == "" || limit <= 0 {
		return nil, nil
	}
	queryPart := func(op string, lim int) ([]SongRecord, error) {
		rows, err := s.DB.Query(`
			SELECT `+similarSongCols+`
			FROM songs s
			WHERE s.genre = ? COLLATE NOCASE AND s.id `+op+` ?
			ORDER BY s.id ASC
			LIMIT ?
		`, genre, pivotID, lim)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanSongs(rows)
	}

	out, err := queryPart(">=", limit)
	if err != nil {
		return nil, err
	}
	if len(out) < limit && pivotID > 0 {
		more, err := queryPart("<", limit-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

// ListSongsByYearRangePivot returns up to limit songs within [fromYear, toYear] using an ID pivot.
func (s *Store) ListSongsByYearRangePivot(fromYear, toYear int, pivotID int64, limit int) ([]SongRecord, error) {
	if limit <= 0 {
		return nil, nil
	}
	queryPart := func(op string, lim int) ([]SongRecord, error) {
		var (
			rowsRows *SongRecord
			_        = rowsRows
		)
		if fromYear > 0 && toYear > 0 {
			rows, err := s.DB.Query(`
				SELECT `+similarSongCols+`
				FROM songs s
				WHERE s.year BETWEEN ? AND ? AND s.id `+op+` ?
				ORDER BY s.id ASC
				LIMIT ?
			`, fromYear, toYear, pivotID, lim)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			return scanSongs(rows)
		}
		rows, err := s.DB.Query(`
			SELECT `+similarSongCols+`
			FROM songs s
			WHERE s.id `+op+` ?
			ORDER BY s.id ASC
			LIMIT ?
		`, pivotID, lim)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanSongs(rows)
	}

	out, err := queryPart(">=", limit)
	if err != nil {
		return nil, err
	}
	if len(out) < limit && pivotID > 0 {
		more, err := queryPart("<", limit-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

// LookupAlbumDirPaths batch-fetches dir_path for the given album IDs.
func (s *Store) LookupAlbumDirPaths(ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	rows, err := s.DB.Query(`SELECT id, dir_path FROM albums WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var dir string
		if err := rows.Scan(&id, &dir); err != nil {
			return nil, err
		}
		out[id] = dir
	}
	return out, rows.Err()
}

// ListPlaylistCooccurringSongs finds up to limit songs that appear in the same user playlist(s)
// as the seed song (or any song by seedArtistID if seedSong is nil).
func (s *Store) ListPlaylistCooccurringSongs(username string, seedSong *SongRecord, seedArtistID int64, limit int) ([]SongRecord, error) {
	if s.UserDB == nil || limit <= 0 {
		return nil, nil
	}
	// Quick exit if user has no playlists at all.
	var plCount int
	if err := s.UserDB.QueryRow(`SELECT COUNT(1) FROM playlists WHERE username = ? OR is_public = 1`, username).Scan(&plCount); err != nil || plCount == 0 {
		return nil, nil
	}

	seedUIDs := make(map[string]bool)
	if seedSong != nil {
		uid, err := s.ResolveOrCreateTrackUID(*seedSong, false)
		if err == nil && uid != "" {
			seedUIDs[uid] = true
		}
	} else if seedArtistID > 0 {
		songs, err := s.ListSongsByArtistPivot(seedArtistID, "", 0, 50)
		if err == nil {
			for _, sg := range songs {
				if uid, uErr := s.ResolveOrCreateTrackUID(sg, false); uErr == nil && uid != "" {
					seedUIDs[uid] = true
				}
			}
		}
	}
	if len(seedUIDs) == 0 {
		return nil, nil
	}

	args := make([]any, 0, len(seedUIDs)+1)
	args = append(args, username)
	placeholders := make([]string, 0, len(seedUIDs))
	for uid := range seedUIDs {
		args = append(args, uid)
		placeholders = append(placeholders, "?")
	}

	// Find playlists containing any seed track, then pull other track_uids from those playlists.
	q := fmt.Sprintf(`
		SELECT DISTINCT ps2.track_uid
		FROM playlist_songs_v2 ps2
		WHERE ps2.playlist_id IN (
			SELECT DISTINCT ps1.playlist_id
			FROM playlist_songs_v2 ps1
			JOIN playlists p ON p.id = ps1.playlist_id
			WHERE (p.username = ? OR p.is_public = 1)
			  AND ps1.track_uid IN (%s)
		)
		LIMIT ?
	`, strings.Join(placeholders, ","))
	args = append(args, limit+len(seedUIDs))

	rows, err := s.UserDB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var coUIDs []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		if !seedUIDs[uid] {
			coUIDs = append(coUIDs, uid)
		}
	}
	if err := rows.Err(); err != nil || len(coUIDs) == 0 {
		return nil, err
	}

	_, uidToSong, err := s.resolveLibraryTracks()
	if err != nil {
		return nil, err
	}
	out := make([]SongRecord, 0, min(len(coUIDs), limit))
	for _, uid := range coUIDs {
		if sg, ok := uidToSong[uid]; ok {
			out = append(out, sg)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// SongUserPrefs holds starred timestamps, ratings, and play stats keyed by library song ID.
type SongUserPrefs struct {
	Starred map[int64]string
	Ratings map[int64]int
	Stats   map[int64]PlayStat
}

// LookupSongUserPrefsForSongs resolves starred/ratings/play_stats ONLY for the given candidate songs,
// avoiding a full-table scan of library.db songs on large libraries.
func (s *Store) LookupSongUserPrefsForSongs(username string, songs []SongRecord) (SongUserPrefs, error) {
	prefs := SongUserPrefs{
		Starred: make(map[int64]string),
		Ratings: make(map[int64]int),
		Stats:   make(map[int64]PlayStat),
	}
	if s.UserDB == nil || len(songs) == 0 {
		return prefs, nil
	}
	idx, err := s.loadUserTrackIndex()
	if err != nil || len(idx.rows) == 0 {
		return prefs, err
	}

	uidToSongIDs := make(map[string][]int64)
	for _, sg := range songs {
		rp := s.relPath(sg.SourcePath)
		if r := idx.matchSong(rp, sg); r != nil {
			uidToSongIDs[r.TrackUID] = append(uidToSongIDs[r.TrackUID], sg.ID)
		}
	}
	if len(uidToSongIDs) == 0 {
		return prefs, nil
	}

	if rows, err := s.UserDB.Query(`SELECT item_uid, starred_at FROM starred_v2 WHERE username = ? AND item_type = 'song'`, username); err == nil {
		for rows.Next() {
			var uid, ts string
			if rows.Scan(&uid, &ts) == nil {
				for _, sid := range uidToSongIDs[uid] {
					prefs.Starred[sid] = ts
				}
			}
		}
		_ = rows.Close()
	}

	if rows, err := s.UserDB.Query(`SELECT item_uid, rating FROM ratings_v2 WHERE username = ? AND item_type = 'song'`, username); err == nil {
		for rows.Next() {
			var uid string
			var rt int
			if rows.Scan(&uid, &rt) == nil {
				for _, sid := range uidToSongIDs[uid] {
					prefs.Ratings[sid] = rt
				}
			}
		}
		_ = rows.Close()
	}

	if rows, err := s.UserDB.Query(`SELECT track_uid, play_count, first_played_at, last_played_at FROM play_stats_v2 WHERE username = ?`, username); err == nil {
		for rows.Next() {
			var uid string
			var ps PlayStat
			if rows.Scan(&uid, &ps.PlayCount, &ps.FirstPlayedAt, &ps.LastPlayedAt) == nil {
				for _, sid := range uidToSongIDs[uid] {
					prefs.Stats[sid] = ps
				}
			}
		}
		_ = rows.Close()
	}

	return prefs, nil
}
