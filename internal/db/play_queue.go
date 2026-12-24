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
	if len(songIDs) == 0 {
		_, err := s.UserDB.Exec(`DELETE FROM play_queue_v2 WHERE username = ?`, username)
		return err
	}

	uids, err := s.resolveSongIDsToUIDs(songIDs)
	if err != nil {
		return err
	}
	if len(uids) == 0 {
		_, err := s.UserDB.Exec(`DELETE FROM play_queue_v2 WHERE username = ?`, username)
		return err
	}

	var currentUID string
	if currentSongID > 0 {
		if sg, err := s.GetSongByID(currentSongID); err == nil && sg != nil {
			currentUID, _ = s.ResolveOrCreateTrackUID(*sg, true)
		}
	}
	if currentUID == "" {
		currentUID = uids[0]
	}

	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		INSERT INTO play_queue_v2 (username, current_track_uid, position_ms, changed_by, changed_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(username) DO UPDATE SET
			current_track_uid = excluded.current_track_uid,
			position_ms       = excluded.position_ms,
			changed_by        = excluded.changed_by,
			changed_at        = excluded.changed_at
	`, username, currentUID, positionMs, changedBy, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM play_queue_songs_v2 WHERE username = ?`, username); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO play_queue_songs_v2 (username, position, track_uid) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for pos, uid := range uids {
		if _, err := stmt.Exec(username, pos, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetPlayQueue(username string) (*PlayQueueRecord, error) {
	var rec PlayQueueRecord
	var currentUID string
	err := s.UserDB.QueryRow(`
		SELECT username, current_track_uid, position_ms, changed_by, changed_at
		FROM play_queue_v2
		WHERE username = ?
	`, username).Scan(&rec.Username, &currentUID, &rec.PositionMs, &rec.ChangedBy, &rec.ChangedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.UserDB.Query(`
		SELECT track_uid FROM play_queue_songs_v2 WHERE username = ? ORDER BY position ASC
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var uids []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		uids = append(uids, u)
	}
	if err := rows.Err(); err != nil || len(uids) == 0 {
		return nil, err
	}

	uidToSong, err := s.resolveTrackUIDsToSongs(uids)
	if err != nil {
		return nil, err
	}

	rec.Songs = make([]SongRecord, 0, len(uids))
	for _, uid := range uids {
		sg, ok := uidToSong[uid]
		if !ok {
			continue
		}
		if rec.CurrentSongID == 0 && uid == currentUID {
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

func (s *Store) ListFrequentAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	stats, err := s.getPlayStatsUIDMap(username)
	if err != nil || len(stats) == 0 {
		return nil, err
	}
	uids := make([]string, 0, len(stats))
	for uid, ps := range stats {
		if ps.PlayCount > 0 {
			uids = append(uids, uid)
		}
	}
	uidToSong, err := s.resolveTrackUIDsToSongs(uids)
	if err != nil {
		return nil, err
	}
	albumPlays := make(map[int64]int)
	for uid, ps := range stats {
		if sg, ok := uidToSong[uid]; ok && ps.PlayCount > 0 {
			albumPlays[sg.AlbumID] += ps.PlayCount
		}
	}
	if len(albumPlays) == 0 {
		return nil, nil
	}
	albumIDs := make([]int64, 0, len(albumPlays))
	for id := range albumPlays {
		albumIDs = append(albumIDs, id)
	}
	albumMap, err := s.GetAlbumsByIDs(albumIDs)
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec   AlbumRecord
		plays int
	}
	matched := make([]pair, 0, len(albumMap))
	for id, a := range albumMap {
		if p := albumPlays[id]; p > 0 {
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

func (s *Store) ListRecentAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	stats, err := s.getPlayStatsUIDMap(username)
	if err != nil || len(stats) == 0 {
		return nil, err
	}
	uids := make([]string, 0, len(stats))
	for uid, ps := range stats {
		if ps.LastPlayedAt != "" {
			uids = append(uids, uid)
		}
	}
	uidToSong, err := s.resolveTrackUIDsToSongs(uids)
	if err != nil {
		return nil, err
	}
	albumLast := make(map[int64]string)
	for uid, ps := range stats {
		if sg, ok := uidToSong[uid]; ok && ps.LastPlayedAt != "" {
			if ps.LastPlayedAt > albumLast[sg.AlbumID] {
				albumLast[sg.AlbumID] = ps.LastPlayedAt
			}
		}
	}
	if len(albumLast) == 0 {
		return nil, nil
	}
	albumIDs := make([]int64, 0, len(albumLast))
	for id := range albumLast {
		albumIDs = append(albumIDs, id)
	}
	albumMap, err := s.GetAlbumsByIDs(albumIDs)
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec  AlbumRecord
		last string
	}
	matched := make([]pair, 0, len(albumMap))
	for id, a := range albumMap {
		if ts := albumLast[id]; ts != "" {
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

func (s *Store) ListHighestRatedAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	albUIDRatings, err := s.getRatingsUIDMap(username, "album")
	if err != nil {
		return nil, err
	}
	songUIDRatings, err := s.getRatingsUIDMap(username, "song")
	if err != nil {
		return nil, err
	}
	if len(albUIDRatings) == 0 && len(songUIDRatings) == 0 {
		return nil, nil
	}

	albRatings := make(map[int64]int, len(albUIDRatings))
	albumIDSet := make(map[int64]struct{}, len(albUIDRatings))
	if len(albUIDRatings) > 0 {
		uids := make([]string, 0, len(albUIDRatings))
		for uid := range albUIDRatings {
			uids = append(uids, uid)
		}
		uidToAlb, err := s.resolveAlbumUIDsToAlbums(uids)
		if err != nil {
			return nil, err
		}
		for uid, rt := range albUIDRatings {
			if a, ok := uidToAlb[uid]; ok && rt > 0 {
				albRatings[a.ID] = rt
				albumIDSet[a.ID] = struct{}{}
			}
		}
	}

	songSum := make(map[int64]int)
	songCnt := make(map[int64]int)
	if len(songUIDRatings) > 0 {
		uids := make([]string, 0, len(songUIDRatings))
		for uid := range songUIDRatings {
			uids = append(uids, uid)
		}
		uidToSong, err := s.resolveTrackUIDsToSongs(uids)
		if err != nil {
			return nil, err
		}
		for uid, rt := range songUIDRatings {
			if sg, ok := uidToSong[uid]; ok && rt > 0 {
				songSum[sg.AlbumID] += rt
				songCnt[sg.AlbumID]++
				albumIDSet[sg.AlbumID] = struct{}{}
			}
		}
	}
	if len(albumIDSet) == 0 {
		return nil, nil
	}

	albumIDs := make([]int64, 0, len(albumIDSet))
	for id := range albumIDSet {
		albumIDs = append(albumIDs, id)
	}
	albumMap, err := s.GetAlbumsByIDs(albumIDs)
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec   AlbumRecord
		score float64
	}
	matched := make([]pair, 0, len(albumMap))
	for id, a := range albumMap {
		if r := albRatings[id]; r > 0 {
			matched = append(matched, pair{rec: a, score: float64(r)})
		} else if c := songCnt[id]; c > 0 {
			matched = append(matched, pair{rec: a, score: float64(songSum[id]) / float64(c)})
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
		       size_bytes, content_type, file_mtime, created_at, content_fp, mbid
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

	songIDs := make([]int64, len(songs))
	for i := range songs {
		songIDs[i] = songs[i].ID
	}
	_, _, stats, _ := s.GetSongPrefsForIDs(username, songIDs)
	sort.Slice(songs, func(i, j int) bool {
		pi := stats[songs[i].ID].PlayCount
		pj := stats[songs[j].ID].PlayCount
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
