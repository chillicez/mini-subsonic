package db

import (
	"database/sql"
	"sort"
	"strings"
	"time"
)

type PlayQueueRecord struct {
	Username      string
	CurrentSongID int64
	PositionMs    int64
	ChangedAt     string
	ChangedBy     string
	Songs         []SongRecord
}

func (s *Store) SavePlayQueue(username string, songIDs []int64, currentSongID, positionMs int64, changedBy string) error {
	// Per Subsonic spec, calling savePlayQueue with no song IDs clears the saved queue.
	if len(songIDs) == 0 {
		_, err := s.UserDB.Exec(`DELETE FROM play_queue WHERE username = ?`, username)
		return err
	}

	entries, err := s.resolveSongEntries(songIDs)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		_, err := s.UserDB.Exec(`DELETE FROM play_queue WHERE username = ?`, username)
		return err
	}

	var currentKey string
	if currentSongID > 0 {
		if sg, err := s.GetSongByID(currentSongID); err == nil && sg != nil {
			currentKey = SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year)
		}
	}
	if currentKey == "" {
		currentKey = entries[0].songKey
	}

	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		INSERT INTO play_queue (username, current_song_key, position_ms, changed_by, changed_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(username) DO UPDATE SET
			current_song_key = excluded.current_song_key,
			position_ms      = excluded.position_ms,
			changed_by       = excluded.changed_by,
			changed_at       = excluded.changed_at
	`, username, currentKey, positionMs, changedBy, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM play_queue_songs WHERE username = ?`, username); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO play_queue_songs (username, position, song_key, title, album, artist, year)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for pos, e := range entries {
		if _, err := stmt.Exec(username, pos, e.songKey, e.title, e.album, e.artist, e.year); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetPlayQueue(username string) (*PlayQueueRecord, error) {
	var rec PlayQueueRecord
	var currentKey string
	err := s.UserDB.QueryRow(`
		SELECT username, current_song_key, position_ms, changed_by, changed_at
		FROM play_queue
		WHERE username = ?
	`, username).Scan(&rec.Username, &currentKey, &rec.PositionMs, &rec.ChangedBy, &rec.ChangedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.UserDB.Query(`
		SELECT song_key FROM play_queue_songs WHERE username = ? ORDER BY position ASC
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}

	songByKey, err := s.loadSongIndexByMetaKey()
	if err != nil {
		return nil, err
	}

	rec.Songs = make([]SongRecord, 0, len(keys))
	for _, k := range keys {
		sg, ok := songByKey[k]
		if !ok {
			continue
		}
		if rec.CurrentSongID == 0 && k == currentKey {
			rec.CurrentSongID = sg.ID
		}
		rec.Songs = append(rec.Songs, sg)
	}
	if len(rec.Songs) == 0 {
		return nil, nil
	}
	if rec.CurrentSongID == 0 {
		rec.CurrentSongID = rec.Songs[0].ID
	}
	return &rec, nil
}

// ListFrequentAlbums returns albums ordered by total song play_count in user.db.
func (s *Store) ListFrequentAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	stats, err := s.GetPlayStatsKeyMap(username)
	if err != nil || len(stats) == 0 {
		return nil, err
	}
	songByKey, err := s.loadSongIndexByMetaKey()
	if err != nil {
		return nil, err
	}
	albumPlays := make(map[int64]int)
	for k, ps := range stats {
		if sg, ok := songByKey[k]; ok && ps.PlayCount > 0 {
			albumPlays[sg.AlbumID] += ps.PlayCount
		}
	}
	if len(albumPlays) == 0 {
		return nil, nil
	}
	albums, err := s.loadAllAlbums()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec   AlbumRecord
		plays int
	}
	var matched []pair
	for _, a := range albums {
		if p := albumPlays[a.ID]; p > 0 {
			matched = append(matched, pair{rec: a, plays: p})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].plays != matched[j].plays {
			return matched[i].plays > matched[j].plays
		}
		return strings.ToLower(matched[i].rec.Name) < strings.ToLower(matched[j].rec.Name)
	})
	return sliceAlbumPairs(matched, limit, offset, func(p pair) AlbumRecord { return p.rec }), nil
}

// ListRecentAlbums returns albums ordered by most recent song last_played_at in user.db.
func (s *Store) ListRecentAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	stats, err := s.GetPlayStatsKeyMap(username)
	if err != nil || len(stats) == 0 {
		return nil, err
	}
	songByKey, err := s.loadSongIndexByMetaKey()
	if err != nil {
		return nil, err
	}
	albumLast := make(map[int64]string)
	for k, ps := range stats {
		if sg, ok := songByKey[k]; ok && ps.LastPlayedAt != "" {
			if ps.LastPlayedAt > albumLast[sg.AlbumID] {
				albumLast[sg.AlbumID] = ps.LastPlayedAt
			}
		}
	}
	if len(albumLast) == 0 {
		return nil, nil
	}
	albums, err := s.loadAllAlbums()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec  AlbumRecord
		last string
	}
	var matched []pair
	for _, a := range albums {
		if ts := albumLast[a.ID]; ts != "" {
			matched = append(matched, pair{rec: a, last: ts})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].last != matched[j].last {
			return matched[i].last > matched[j].last
		}
		return strings.ToLower(matched[i].rec.Name) < strings.ToLower(matched[j].rec.Name)
	})
	return sliceAlbumPairs(matched, limit, offset, func(p pair) AlbumRecord { return p.rec }), nil
}

// ListHighestRatedAlbums returns albums ordered by explicit album rating (or average rated song rating).
func (s *Store) ListHighestRatedAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	albRatings, err := s.GetRatingsKeyMap(username, "album")
	if err != nil {
		return nil, err
	}
	songRatings, err := s.GetRatingsKeyMap(username, "song")
	if err != nil {
		return nil, err
	}
	if len(albRatings) == 0 && len(songRatings) == 0 {
		return nil, nil
	}

	songSum := make(map[int64]int)
	songCnt := make(map[int64]int)
	if len(songRatings) > 0 {
		songByKey, err := s.loadSongIndexByMetaKey()
		if err != nil {
			return nil, err
		}
		for k, rt := range songRatings {
			if sg, ok := songByKey[k]; ok && rt > 0 {
				songSum[sg.AlbumID] += rt
				songCnt[sg.AlbumID]++
			}
		}
	}

	albums, err := s.loadAllAlbums()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec   AlbumRecord
		score float64
	}
	var matched []pair
	for _, a := range albums {
		if r := albRatings[AlbumMetaKey(a.Name, a.ArtistName, a.Year)]; r > 0 {
			matched = append(matched, pair{rec: a, score: float64(r)})
		} else if c := songCnt[a.ID]; c > 0 {
			matched = append(matched, pair{rec: a, score: float64(songSum[a.ID]) / float64(c)})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return strings.ToLower(matched[i].rec.Name) < strings.ToLower(matched[j].rec.Name)
	})
	return sliceAlbumPairs(matched, limit, offset, func(p pair) AlbumRecord { return p.rec }), nil
}

// ListTopSongsByArtist returns tracks by artistName ordered by user play_count DESC.
func (s *Store) ListTopSongsByArtist(username, artistName string, count int) ([]SongRecord, error) {
	artistName = strings.TrimSpace(artistName)
	if artistName == "" {
		return nil, nil
	}
	if count <= 0 {
		count = 50
	}
	rows, err := s.DB.Query(`
		SELECT id, album_id, artist_id, source_path, cue_index,
		       track_no, disc_no, title, artist, album, album_artist,
		       year, genre, duration_sec, start_sec, end_sec,
		       is_cue_track, suffix, bit_rate, sample_rate, channels,
		       size_bytes, content_type, file_mtime, created_at
		FROM songs
		WHERE artist = ? COLLATE NOCASE OR album_artist = ? COLLATE NOCASE
		ORDER BY id ASC
	`, artistName, artistName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	songs, err := scanSongs(rows)
	if err != nil || len(songs) == 0 {
		return nil, err
	}

	stats, _ := s.GetPlayStatsKeyMap(username)
	sort.Slice(songs, func(i, j int) bool {
		pi := stats[SongMetaKey(songs[i].Title, songs[i].Album, songs[i].Artist, songs[i].Year)].PlayCount
		pj := stats[SongMetaKey(songs[j].Title, songs[j].Album, songs[j].Artist, songs[j].Year)].PlayCount
		if pi != pj {
			return pi > pj
		}
		return songs[i].ID < songs[j].ID
	})
	if len(songs) > count {
		songs = songs[:count]
	}
	return songs, nil
}

func (s *Store) loadAllAlbums() ([]AlbumRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, artist_id, name, artist_name, dir_path, year, genre,
		       cover_source_type, cover_source_path, cover_hash,
		       song_count, duration_sec, created_at
		FROM albums
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlbums(rows)
}

func sliceAlbumPairs[T any](items []T, limit, offset int, extract func(T) AlbumRecord) []AlbumRecord {
	if offset > 0 {
		if offset >= len(items) {
			return nil
		}
		items = items[offset:]
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	out := make([]AlbumRecord, len(items))
	for i, it := range items {
		out[i] = extract(it)
	}
	return out
}
