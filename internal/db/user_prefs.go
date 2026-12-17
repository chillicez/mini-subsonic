package db

import (
	"log/slog"
	"sort"
	"strings"
	"time"
)

type BookmarkRecord struct {
	Username   string
	SongID     int64
	PositionMs int64
	Comment    string
	CreatedAt  string
	ChangedAt  string
	Song       SongRecord
}

type PlayStat struct {
	PlayCount     int
	FirstPlayedAt string
	LastPlayedAt  string
}

func (s *Store) UpsertBookmark(username string, songID, positionMs int64, comment string) error {
	sg, err := s.GetSongByID(songID)
	if err != nil || sg == nil {
		return err
	}
	uid, err := s.ResolveOrCreateTrackUID(*sg, true)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.UserDB.Exec(`
		INSERT INTO bookmarks_v2 (username, track_uid, position_ms, comment, created_at, changed_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(username, track_uid) DO UPDATE SET
			position_ms = excluded.position_ms,
			comment     = excluded.comment,
			changed_at  = excluded.changed_at
	`, username, uid, positionMs, comment, now, now)
	return err
}

func (s *Store) DeleteBookmark(username string, songID int64) error {
	sg, err := s.GetSongByID(songID)
	if err != nil || sg == nil {
		return err
	}
	uid, err := s.ResolveOrCreateTrackUID(*sg, false)
	if err != nil || uid == "" {
		return err
	}
	_, err = s.UserDB.Exec(`DELETE FROM bookmarks_v2 WHERE username = ? AND track_uid = ?`, username, uid)
	return err
}

func (s *Store) ListBookmarks(username string) ([]BookmarkRecord, error) {
	rows, err := s.UserDB.Query(`
		SELECT username, track_uid, position_ms, comment, created_at, changed_at
		FROM bookmarks_v2
		WHERE username = ?
		ORDER BY changed_at DESC
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawBM struct {
		username   string
		trackUID   string
		positionMs int64
		comment    string
		createdAt  string
		changedAt  string
	}
	var rawList []rawBM
	for rows.Next() {
		var r rawBM
		if err := rows.Scan(&r.username, &r.trackUID, &r.positionMs, &r.comment, &r.createdAt, &r.changedAt); err != nil {
			return nil, err
		}
		rawList = append(rawList, r)
	}
	if err := rows.Err(); err != nil || len(rawList) == 0 {
		return nil, err
	}

	_, uidToSong, err := s.resolveLibraryTracks()
	if err != nil {
		return nil, err
	}
	out := make([]BookmarkRecord, 0, len(rawList))
	for _, r := range rawList {
		sg, ok := uidToSong[r.trackUID]
		if !ok {
			continue
		}
		out = append(out, BookmarkRecord{
			Username:   r.username,
			SongID:     sg.ID,
			PositionMs: r.positionMs,
			Comment:    r.comment,
			CreatedAt:  r.createdAt,
			ChangedAt:  r.changedAt,
			Song:       sg,
		})
	}
	return out, nil
}

func (s *Store) resolveItemUID(itemType string, id int64, create bool) (string, error) {
	switch itemType {
	case "song":
		sg, err := s.GetSongByID(id)
		if err != nil || sg == nil {
			return "", err
		}
		return s.ResolveOrCreateTrackUID(*sg, create)
	case "album":
		al, err := s.GetAlbumByID(id)
		if err != nil || al == nil {
			return "", err
		}
		idx, err := s.loadUserAlbumIndex()
		if err != nil {
			return "", err
		}
		return s.resolveAlbumUIDWithIndex(idx, *al, create)
	case "artist":
		ar, err := s.GetArtistByID(id)
		if err != nil || ar == nil {
			return "", err
		}
		idx, err := s.loadUserArtistIndex()
		if err != nil {
			return "", err
		}
		return s.resolveArtistUIDWithIndex(idx, *ar, create)
	default:
		return "", nil
	}
}

func (s *Store) StarItems(username, itemType string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var uids []string
	for _, id := range ids {
		uid, err := s.resolveItemUID(itemType, id, true)
		if err != nil {
			return err
		}
		if uid != "" {
			uids = append(uids, uid)
		}
	}
	if len(uids) == 0 {
		return nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO starred_v2 (username, item_type, item_uid, starred_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(username, item_type, item_uid) DO UPDATE SET starred_at = excluded.starred_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, uid := range uids {
		if _, err := stmt.Exec(username, itemType, uid, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UnstarItems(username, itemType string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var uids []string
	for _, id := range ids {
		uid, err := s.resolveItemUID(itemType, id, false)
		if err != nil {
			return err
		}
		if uid != "" {
			uids = append(uids, uid)
		}
	}
	if len(uids) == 0 {
		return nil
	}

	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`DELETE FROM starred_v2 WHERE username = ? AND item_type = ? AND item_uid = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, uid := range uids {
		if _, err := stmt.Exec(username, itemType, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetRating(username, itemType string, itemID int64, rating int) error {
	uid, err := s.resolveItemUID(itemType, itemID, rating > 0)
	if err != nil || uid == "" {
		return err
	}
	if rating <= 0 {
		_, err := s.UserDB.Exec(
			`DELETE FROM ratings_v2 WHERE username = ? AND item_type = ? AND item_uid = ?`,
			username, itemType, uid,
		)
		return err
	}
	if rating > 5 {
		rating = 5
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.UserDB.Exec(`
		INSERT INTO ratings_v2 (username, item_type, item_uid, rating, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(username, item_type, item_uid) DO UPDATE SET
			rating     = excluded.rating,
			updated_at = excluded.updated_at
	`, username, itemType, uid, rating, now)
	return err
}

func (s *Store) getStarredUIDMap(username, itemType string) (map[string]string, error) {
	rows, err := s.UserDB.Query(
		`SELECT item_uid, starred_at FROM starred_v2 WHERE username = ? AND item_type = ?`,
		username, itemType,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var uid, ts string
		if err := rows.Scan(&uid, &ts); err != nil {
			return nil, err
		}
		out[uid] = ts
	}
	return out, rows.Err()
}

func (s *Store) getRatingsUIDMap(username, itemType string) (map[string]int, error) {
	rows, err := s.UserDB.Query(
		`SELECT item_uid, rating FROM ratings_v2 WHERE username = ? AND item_type = ?`,
		username, itemType,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]int)
	for rows.Next() {
		var uid string
		var r int
		if err := rows.Scan(&uid, &r); err != nil {
			return nil, err
		}
		out[uid] = r
	}
	return out, rows.Err()
}

func (s *Store) getPlayStatsUIDMap(username string) (map[string]PlayStat, error) {
	rows, err := s.UserDB.Query(
		`SELECT track_uid, play_count, first_played_at, last_played_at FROM play_stats_v2 WHERE username = ?`,
		username,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]PlayStat)
	for rows.Next() {
		var uid string
		var ps PlayStat
		if err := rows.Scan(&uid, &ps.PlayCount, &ps.FirstPlayedAt, &ps.LastPlayedAt); err != nil {
			return nil, err
		}
		out[uid] = ps
	}
	return out, rows.Err()
}

// GetStarredIDMap resolves a user's starred items into current library.db IDs -> starred_at.
func (s *Store) GetStarredIDMap(username, itemType string) (map[int64]string, error) {
	uidMap, err := s.getStarredUIDMap(username, itemType)
	if err != nil || len(uidMap) == 0 {
		return nil, err
	}
	var idToUID map[int64]string
	switch itemType {
	case "song":
		idToUID, _, err = s.resolveLibraryTracks()
	case "album":
		idToUID, _, err = s.resolveLibraryAlbums()
	case "artist":
		idToUID, _, err = s.resolveLibraryArtists()
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(uidMap))
	for id, uid := range idToUID {
		if ts, ok := uidMap[uid]; ok {
			out[id] = ts
		}
	}
	return out, nil
}

// GetRatingsIDMap resolves a user's ratings into current library.db IDs -> rating.
func (s *Store) GetRatingsIDMap(username, itemType string) (map[int64]int, error) {
	uidMap, err := s.getRatingsUIDMap(username, itemType)
	if err != nil || len(uidMap) == 0 {
		return nil, err
	}
	var idToUID map[int64]string
	switch itemType {
	case "song":
		idToUID, _, err = s.resolveLibraryTracks()
	case "album":
		idToUID, _, err = s.resolveLibraryAlbums()
	case "artist":
		idToUID, _, err = s.resolveLibraryArtists()
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(uidMap))
	for id, uid := range idToUID {
		if r, ok := uidMap[uid]; ok {
			out[id] = r
		}
	}
	return out, nil
}

// GetPlayStatsIDMap resolves a user's play stats into current library.db song IDs -> PlayStat.
func (s *Store) GetPlayStatsIDMap(username string) (map[int64]PlayStat, error) {
	uidMap, err := s.getPlayStatsUIDMap(username)
	if err != nil || len(uidMap) == 0 {
		return nil, err
	}
	idToUID, _, err := s.resolveLibraryTracks()
	if err != nil {
		return nil, err
	}
	out := make(map[int64]PlayStat, len(uidMap))
	for id, uid := range idToUID {
		if ps, ok := uidMap[uid]; ok {
			out[id] = ps
		}
	}
	return out, nil
}

// RecordSongPlay increments play_count and updates first_played_at / last_played_at in user.db.
func (s *Store) RecordSongPlay(username string, sg SongRecord, playedAt time.Time) error {
	uid, err := s.ResolveOrCreateTrackUID(sg, true)
	if err != nil {
		return err
	}
	if playedAt.IsZero() {
		playedAt = time.Now().UTC()
	} else {
		playedAt = playedAt.UTC()
	}
	ts := playedAt.Format(time.RFC3339)
	_, err = s.UserDB.Exec(`
		INSERT INTO play_stats_v2 (username, track_uid, play_count, first_played_at, last_played_at)
		VALUES (?, ?, 1, ?, ?)
		ON CONFLICT(username, track_uid) DO UPDATE SET
			play_count     = play_stats_v2.play_count + 1,
			last_played_at = CASE WHEN excluded.last_played_at > play_stats_v2.last_played_at THEN excluded.last_played_at ELSE play_stats_v2.last_played_at END
	`, username, uid, ts, ts)
	return err
}

func (s *Store) ListStarredArtists(username string) ([]ArtistRecord, error) {
	uidMap, err := s.getStarredUIDMap(username, "artist")
	if err != nil || len(uidMap) == 0 {
		return nil, err
	}
	_, uidToArtist, err := s.resolveLibraryArtists()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec ArtistRecord
		ts  string
	}
	var matched []pair
	for uid, ts := range uidMap {
		if a, ok := uidToArtist[uid]; ok {
			matched = append(matched, pair{rec: a, ts: ts})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].ts != matched[j].ts {
			return matched[i].ts > matched[j].ts
		}
		return strings.ToLower(matched[i].rec.Name) < strings.ToLower(matched[j].rec.Name)
	})
	out := make([]ArtistRecord, len(matched))
	for i, p := range matched {
		out[i] = p.rec
	}
	return out, nil
}

func (s *Store) ListStarredAlbums(username string, limit, offset int) ([]AlbumRecord, error) {
	uidMap, err := s.getStarredUIDMap(username, "album")
	if err != nil || len(uidMap) == 0 {
		return nil, err
	}
	_, uidToAlbum, err := s.resolveLibraryAlbums()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec AlbumRecord
		ts  string
	}
	var matched []pair
	for uid, ts := range uidMap {
		if a, ok := uidToAlbum[uid]; ok {
			matched = append(matched, pair{rec: a, ts: ts})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].ts != matched[j].ts {
			return matched[i].ts > matched[j].ts
		}
		return strings.ToLower(matched[i].rec.Name) < strings.ToLower(matched[j].rec.Name)
	})
	return sliceAlbumPairs(matched, limit, offset, func(p pair) AlbumRecord { return p.rec }), nil
}

func (s *Store) ListStarredSongs(username string) ([]SongRecord, error) {
	uidMap, err := s.getStarredUIDMap(username, "song")
	if err != nil || len(uidMap) == 0 {
		return nil, err
	}
	_, uidToSong, err := s.resolveLibraryTracks()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec SongRecord
		ts  string
	}
	var matched []pair
	for uid, ts := range uidMap {
		if sg, ok := uidToSong[uid]; ok {
			matched = append(matched, pair{rec: sg, ts: ts})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].ts != matched[j].ts {
			return matched[i].ts > matched[j].ts
		}
		return matched[i].rec.ID < matched[j].rec.ID
	})
	out := make([]SongRecord, len(matched))
	for i, p := range matched {
		out[i] = p.rec
	}
	return out, nil
}

// migrateLegacyUserTables performs a best-effort one-time migration from v0.7/v0.8 tables into *_v2 UID tables.
func (s *Store) migrateLegacyUserTables() {
	var v2Count int
	if err := s.UserDB.QueryRow(`SELECT COUNT(*) FROM user_tracks`).Scan(&v2Count); err != nil || v2Count > 0 {
		return
	}
	// Migrate legacy v0.8 user.db bookmarks if present
	rows, err := s.UserDB.Query(`SELECT username, title, album, artist, year, position_ms, comment, created_at, changed_at FROM bookmarks`)
	if err == nil {
		migrated := 0
		for rows.Next() {
			var u, title, album, artist, comment, createdAt, changedAt string
			var year int
			var pos int64
			if err := rows.Scan(&u, &title, &album, &artist, &year, &pos, &comment, &createdAt, &changedAt); err == nil {
				uid, err := s.ResolveOrCreateTrackUID(SongRecord{Title: title, Album: album, Artist: artist, Year: year}, true)
				if err == nil && uid != "" {
					if _, err := s.UserDB.Exec(`
						INSERT OR IGNORE INTO bookmarks_v2 (username, track_uid, position_ms, comment, created_at, changed_at)
						VALUES (?, ?, ?, ?, ?, ?)
					`, u, uid, pos, comment, createdAt, changedAt); err == nil {
						migrated++
					}
				}
			}
		}
		rows.Close()
		if migrated > 0 {
			slog.Info("migrated v1 user.db bookmarks to UID registry", "count", migrated)
		}
	}
}
