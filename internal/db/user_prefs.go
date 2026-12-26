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

	uids := make([]string, 0, len(rawList))
	for _, r := range rawList {
		uids = append(uids, r.trackUID)
	}
	uidToSong, err := s.resolveTrackUIDsToSongs(uids)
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
		return s.resolveAlbumUID(*al, create)
	case "artist":
		ar, err := s.GetArtistByID(id)
		if err != nil || ar == nil {
			return "", err
		}
		return s.resolveArtistUID(*ar, create)
	default:
		return "", nil
	}
}

func (s *Store) resolveItemUIDsBatch(itemType string, ids []int64, create bool) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	uids := make([]string, 0, len(ids))
	switch itemType {
	case "song":
		songs, err := s.GetSongsByIDs(ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			sg, ok := songs[id]
			if !ok {
				continue
			}
			uid, err := s.ResolveOrCreateTrackUID(sg, create)
			if err != nil {
				return nil, err
			}
			if uid != "" {
				uids = append(uids, uid)
			}
		}
	case "album":
		albums, err := s.GetAlbumsByIDs(ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			al, ok := albums[id]
			if !ok {
				continue
			}
			uid, err := s.resolveAlbumUID(al, create)
			if err != nil {
				return nil, err
			}
			if uid != "" {
				uids = append(uids, uid)
			}
		}
	case "artist":
		artists, err := s.GetArtistsByIDs(ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			ar, ok := artists[id]
			if !ok {
				continue
			}
			uid, err := s.resolveArtistUID(ar, create)
			if err != nil {
				return nil, err
			}
			if uid != "" {
				uids = append(uids, uid)
			}
		}
	}
	return uids, nil
}

func (s *Store) StarItems(username, itemType string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	uids, err := s.resolveItemUIDsBatch(itemType, ids, true)
	if err != nil {
		return err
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
	uids, err := s.resolveItemUIDsBatch(itemType, ids, false)
	if err != nil {
		return err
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

// GetSongPrefsForIDs fetches starred timestamps, ratings, and play stats only for the given song IDs,
// using batched indexed lookups and short-circuiting when the user has no song preferences.
func (s *Store) GetSongPrefsForIDs(username string, songIDs []int64) (map[int64]string, map[int64]int, map[int64]PlayStat, error) {
	starred := make(map[int64]string)
	ratings := make(map[int64]int)
	stats := make(map[int64]PlayStat)
	if len(songIDs) == 0 {
		return starred, ratings, stats, nil
	}
	var hasAny int
	if err := s.UserDB.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM starred_v2 WHERE username = ? AND item_type = 'song')
		    OR EXISTS(SELECT 1 FROM ratings_v2 WHERE username = ? AND item_type = 'song')
		    OR EXISTS(SELECT 1 FROM play_stats_v2 WHERE username = ?)
	`, username, username, username).Scan(&hasAny); err != nil {
		return starred, ratings, stats, err
	}
	if hasAny == 0 {
		return starred, ratings, stats, nil
	}
	songs, err := s.GetSongsByIDs(songIDs)
	if err != nil || len(songs) == 0 {
		return starred, ratings, stats, err
	}
	matchedRows, err := s.batchLookupUserTracks(songs)
	if err != nil {
		return nil, nil, nil, err
	}
	uidToSongIDs := make(map[string][]int64, len(matchedRows))
	uids := make([]string, 0, len(matchedRows))
	for id, r := range matchedRows {
		if _, exists := uidToSongIDs[r.TrackUID]; !exists {
			uids = append(uids, r.TrackUID)
		}
		uidToSongIDs[r.TrackUID] = append(uidToSongIDs[r.TrackUID], id)
	}
	if len(uids) == 0 {
		return starred, ratings, stats, nil
	}

	for start := 0; start < len(uids); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(uids) {
			end = len(uids)
		}
		chunk := uids[start:end]
		ph := makePlaceholders(len(chunk))

		argsStar := make([]any, 0, len(chunk)+2)
		argsStar = append(argsStar, username, "song")
		for _, u := range chunk {
			argsStar = append(argsStar, u)
		}
		rows, err := s.UserDB.Query(
			`SELECT item_uid, starred_at FROM starred_v2 WHERE username = ? AND item_type = ? AND item_uid IN (`+ph+`)`,
			argsStar...,
		)
		if err != nil {
			return nil, nil, nil, err
		}
		for rows.Next() {
			var uid, ts string
			if err := rows.Scan(&uid, &ts); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			for _, id := range uidToSongIDs[uid] {
				starred[id] = ts
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, nil, err
		}

		rows, err = s.UserDB.Query(
			`SELECT item_uid, rating FROM ratings_v2 WHERE username = ? AND item_type = ? AND item_uid IN (`+ph+`)`,
			argsStar...,
		)
		if err != nil {
			return nil, nil, nil, err
		}
		for rows.Next() {
			var uid string
			var rt int
			if err := rows.Scan(&uid, &rt); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			for _, id := range uidToSongIDs[uid] {
				ratings[id] = rt
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, nil, err
		}

		argsStats := make([]any, 0, len(chunk)+1)
		argsStats = append(argsStats, username)
		for _, u := range chunk {
			argsStats = append(argsStats, u)
		}
		rows, err = s.UserDB.Query(
			`SELECT track_uid, play_count, first_played_at, last_played_at FROM play_stats_v2 WHERE username = ? AND track_uid IN (`+ph+`)`,
			argsStats...,
		)
		if err != nil {
			return nil, nil, nil, err
		}
		for rows.Next() {
			var uid string
			var ps PlayStat
			if err := rows.Scan(&uid, &ps.PlayCount, &ps.FirstPlayedAt, &ps.LastPlayedAt); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			for _, id := range uidToSongIDs[uid] {
				stats[id] = ps
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, nil, err
		}
	}
	return starred, ratings, stats, nil
}

// GetAlbumPrefsForIDs fetches starred timestamps and ratings only for the given album IDs,
// using batched indexed lookups and short-circuiting when the user has no album preferences.
func (s *Store) GetAlbumPrefsForIDs(username string, albumIDs []int64) (map[int64]string, map[int64]int, error) {
	starred := make(map[int64]string)
	ratings := make(map[int64]int)
	if len(albumIDs) == 0 {
		return starred, ratings, nil
	}
	var hasAny int
	if err := s.UserDB.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM starred_v2 WHERE username = ? AND item_type = 'album')
		    OR EXISTS(SELECT 1 FROM ratings_v2 WHERE username = ? AND item_type = 'album')
	`, username, username).Scan(&hasAny); err != nil {
		return starred, ratings, err
	}
	if hasAny == 0 {
		return starred, ratings, nil
	}
	albums, err := s.GetAlbumsByIDs(albumIDs)
	if err != nil || len(albums) == 0 {
		return starred, ratings, err
	}
	matchedRows, err := s.batchLookupUserAlbums(albums)
	if err != nil {
		return nil, nil, err
	}
	uidToAlbumIDs := make(map[string][]int64, len(matchedRows))
	uids := make([]string, 0, len(matchedRows))
	for id, r := range matchedRows {
		if _, exists := uidToAlbumIDs[r.AlbumUID]; !exists {
			uids = append(uids, r.AlbumUID)
		}
		uidToAlbumIDs[r.AlbumUID] = append(uidToAlbumIDs[r.AlbumUID], id)
	}
	if len(uids) == 0 {
		return starred, ratings, nil
	}
	for start := 0; start < len(uids); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(uids) {
			end = len(uids)
		}
		chunk := uids[start:end]
		ph := makePlaceholders(len(chunk))
		args := make([]any, 0, len(chunk)+2)
		args = append(args, username, "album")
		for _, u := range chunk {
			args = append(args, u)
		}
		rows, err := s.UserDB.Query(
			`SELECT item_uid, starred_at FROM starred_v2 WHERE username = ? AND item_type = ? AND item_uid IN (`+ph+`)`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var uid, ts string
			if err := rows.Scan(&uid, &ts); err != nil {
				rows.Close()
				return nil, nil, err
			}
			for _, id := range uidToAlbumIDs[uid] {
				starred[id] = ts
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, err
		}

		rows, err = s.UserDB.Query(
			`SELECT item_uid, rating FROM ratings_v2 WHERE username = ? AND item_type = ? AND item_uid IN (`+ph+`)`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var uid string
			var rt int
			if err := rows.Scan(&uid, &rt); err != nil {
				rows.Close()
				return nil, nil, err
			}
			for _, id := range uidToAlbumIDs[uid] {
				ratings[id] = rt
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return starred, ratings, nil
}

// GetArtistPrefsForIDs fetches starred timestamps and ratings only for the given artist IDs.
func (s *Store) GetArtistPrefsForIDs(username string, artistIDs []int64) (map[int64]string, map[int64]int, error) {
	starred := make(map[int64]string)
	ratings := make(map[int64]int)
	if len(artistIDs) == 0 {
		return starred, ratings, nil
	}
	starUIDs, err := s.getStarredUIDMap(username, "artist")
	if err != nil {
		return nil, nil, err
	}
	rateUIDs, err := s.getRatingsUIDMap(username, "artist")
	if err != nil {
		return nil, nil, err
	}
	if len(starUIDs) == 0 && len(rateUIDs) == 0 {
		return starred, ratings, nil
	}
	artists, err := s.GetArtistsByIDs(artistIDs)
	if err != nil || len(artists) == 0 {
		return starred, ratings, err
	}
	normToIDs := make(map[string][]int64, len(artists))
	norms := make([]string, 0, len(artists))
	for id, ar := range artists {
		nn := NormalizeMeta(ar.Name)
		if _, exists := normToIDs[nn]; !exists {
			norms = append(norms, nn)
		}
		normToIDs[nn] = append(normToIDs[nn], id)
	}
	for start := 0; start < len(norms); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(norms) {
			end = len(norms)
		}
		chunk := norms[start:end]
		args := make([]any, len(chunk))
		for i, n := range chunk {
			args[i] = n
		}
		rows, err := s.UserDB.Query(
			`SELECT artist_uid, norm_name FROM user_artists WHERE norm_name IN (`+makePlaceholders(len(chunk))+`)`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var uid, nn string
			if err := rows.Scan(&uid, &nn); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if ts, ok := starUIDs[uid]; ok {
				for _, id := range normToIDs[nn] {
					starred[id] = ts
				}
			}
			if rt, ok := rateUIDs[uid]; ok {
				for _, id := range normToIDs[nn] {
					ratings[id] = rt
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return starred, ratings, nil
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
	uids := make([]string, 0, len(uidMap))
	for uid := range uidMap {
		uids = append(uids, uid)
	}
	uidToArtist, err := s.resolveArtistUIDsToArtists(uids)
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
	uids := make([]string, 0, len(uidMap))
	for uid := range uidMap {
		uids = append(uids, uid)
	}
	uidToAlbum, err := s.resolveAlbumUIDsToAlbums(uids)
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
	uids := make([]string, 0, len(uidMap))
	for uid := range uidMap {
		uids = append(uids, uid)
	}
	uidToSong, err := s.resolveTrackUIDsToSongs(uids)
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
