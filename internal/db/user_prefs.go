package db

import (
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SongMetaKey computes a path-independent identity key for a track from (title, album, artist, year).
func SongMetaKey(title, album, artist string, year int) string {
	return strings.ToLower(strings.TrimSpace(title)) + "\x00" +
		strings.ToLower(strings.TrimSpace(album)) + "\x00" +
		strings.ToLower(strings.TrimSpace(artist)) + "\x00" +
		strconv.Itoa(year)
}

// AlbumMetaKey computes a path-independent identity key for an album from (name, artist, year).
func AlbumMetaKey(name, artistName string, year int) string {
	return strings.ToLower(strings.TrimSpace(name)) + "\x00" +
		strings.ToLower(strings.TrimSpace(artistName)) + "\x00" +
		strconv.Itoa(year)
}

// ArtistMetaKey computes a path-independent identity key for an artist from name.
func ArtistMetaKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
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

type PlayStat struct {
	PlayCount     int
	FirstPlayedAt string
	LastPlayedAt  string
}

func (s *Store) UpsertBookmark(username string, songID, positionMs int64, comment string) error {
	sg, err := s.GetSongByID(songID)
	if err != nil {
		return err
	}
	if sg == nil {
		return nil
	}
	key := SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.UserDB.Exec(`
		INSERT INTO bookmarks (username, song_key, title, album, artist, year, position_ms, comment, created_at, changed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(username, song_key) DO UPDATE SET
			title       = excluded.title,
			album       = excluded.album,
			artist      = excluded.artist,
			year        = excluded.year,
			position_ms = excluded.position_ms,
			comment     = excluded.comment,
			changed_at  = excluded.changed_at
	`, username, key, sg.Title, sg.Album, sg.Artist, sg.Year, positionMs, comment, now, now)
	return err
}

func (s *Store) DeleteBookmark(username string, songID int64) error {
	sg, err := s.GetSongByID(songID)
	if err != nil {
		return err
	}
	if sg == nil {
		return nil
	}
	key := SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year)
	_, err = s.UserDB.Exec(`DELETE FROM bookmarks WHERE username = ? AND song_key = ?`, username, key)
	return err
}

func (s *Store) ListBookmarks(username string) ([]BookmarkRecord, error) {
	rows, err := s.UserDB.Query(`
		SELECT username, song_key, position_ms, comment, created_at, changed_at
		FROM bookmarks
		WHERE username = ?
		ORDER BY changed_at DESC
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawBM struct {
		username   string
		songKey    string
		positionMs int64
		comment    string
		createdAt  string
		changedAt  string
	}
	var rawList []rawBM
	for rows.Next() {
		var r rawBM
		if err := rows.Scan(&r.username, &r.songKey, &r.positionMs, &r.comment, &r.createdAt, &r.changedAt); err != nil {
			return nil, err
		}
		rawList = append(rawList, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(rawList) == 0 {
		return nil, nil
	}

	songByKey, err := s.loadSongIndexByMetaKey()
	if err != nil {
		return nil, err
	}
	out := make([]BookmarkRecord, 0, len(rawList))
	for _, r := range rawList {
		sg, ok := songByKey[r.songKey]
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

func (s *Store) StarItems(username, itemType string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO starred (username, item_type, item_key, title, album, artist, year, starred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(username, item_type, item_key) DO UPDATE SET
			title      = excluded.title,
			album      = excluded.album,
			artist     = excluded.artist,
			year       = excluded.year,
			starred_at = excluded.starred_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, id := range ids {
		key, title, album, artist, year, ok, err := s.resolveItemMeta(itemType, id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := stmt.Exec(username, itemType, key, title, album, artist, year, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UnstarItems(username, itemType string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`DELETE FROM starred WHERE username = ? AND item_type = ? AND item_key = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, id := range ids {
		key, _, _, _, _, ok, err := s.resolveItemMeta(itemType, id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := stmt.Exec(username, itemType, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetRating(username, itemType string, itemID int64, rating int) error {
	key, title, album, artist, year, ok, err := s.resolveItemMeta(itemType, itemID)
	if err != nil || !ok {
		return err
	}
	if rating <= 0 {
		_, err := s.UserDB.Exec(
			`DELETE FROM ratings WHERE username = ? AND item_type = ? AND item_key = ?`,
			username, itemType, key,
		)
		return err
	}
	if rating > 5 {
		rating = 5
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.UserDB.Exec(`
		INSERT INTO ratings (username, item_type, item_key, title, album, artist, year, rating, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(username, item_type, item_key) DO UPDATE SET
			title      = excluded.title,
			album      = excluded.album,
			artist     = excluded.artist,
			year       = excluded.year,
			rating     = excluded.rating,
			updated_at = excluded.updated_at
	`, username, itemType, key, title, album, artist, year, rating, now)
	return err
}

// GetStarredKeyMap returns map[item_key]starred_at for a user and item_type.
func (s *Store) GetStarredKeyMap(username, itemType string) (map[string]string, error) {
	rows, err := s.UserDB.Query(
		`SELECT item_key, starred_at FROM starred WHERE username = ? AND item_type = ?`,
		username, itemType,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var key, ts string
		if err := rows.Scan(&key, &ts); err != nil {
			return nil, err
		}
		out[key] = ts
	}
	return out, rows.Err()
}

// GetRatingsKeyMap returns map[item_key]rating for a user and item_type.
func (s *Store) GetRatingsKeyMap(username, itemType string) (map[string]int, error) {
	rows, err := s.UserDB.Query(
		`SELECT item_key, rating FROM ratings WHERE username = ? AND item_type = ?`,
		username, itemType,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]int)
	for rows.Next() {
		var key string
		var r int
		if err := rows.Scan(&key, &r); err != nil {
			return nil, err
		}
		out[key] = r
	}
	return out, rows.Err()
}

// RecordSongPlay increments play_count and updates first_played_at / last_played_at in user.db.
func (s *Store) RecordSongPlay(username string, sg SongRecord, playedAt time.Time) error {
	if playedAt.IsZero() {
		playedAt = time.Now().UTC()
	} else {
		playedAt = playedAt.UTC()
	}
	ts := playedAt.Format(time.RFC3339)
	key := SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year)
	_, err := s.UserDB.Exec(`
		INSERT INTO play_stats (username, song_key, title, album, artist, year, play_count, first_played_at, last_played_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT(username, song_key) DO UPDATE SET
			title          = excluded.title,
			album          = excluded.album,
			artist         = excluded.artist,
			year           = excluded.year,
			play_count     = play_stats.play_count + 1,
			last_played_at = CASE WHEN excluded.last_played_at > play_stats.last_played_at THEN excluded.last_played_at ELSE play_stats.last_played_at END
	`, username, key, sg.Title, sg.Album, sg.Artist, sg.Year, ts, ts)
	return err
}

// GetPlayStatsKeyMap returns map[song_key]PlayStat for a user.
func (s *Store) GetPlayStatsKeyMap(username string) (map[string]PlayStat, error) {
	rows, err := s.UserDB.Query(
		`SELECT song_key, play_count, first_played_at, last_played_at FROM play_stats WHERE username = ?`,
		username,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]PlayStat)
	for rows.Next() {
		var key string
		var ps PlayStat
		if err := rows.Scan(&key, &ps.PlayCount, &ps.FirstPlayedAt, &ps.LastPlayedAt); err != nil {
			return nil, err
		}
		out[key] = ps
	}
	return out, rows.Err()
}

func (s *Store) ListStarredArtists(username string) ([]ArtistRecord, error) {
	starredMap, err := s.GetStarredKeyMap(username, "artist")
	if err != nil || len(starredMap) == 0 {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT id, name, album_count FROM artists`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var artists []ArtistRecord
	for rows.Next() {
		var a ArtistRecord
		if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount); err != nil {
			return nil, err
		}
		artists = append(artists, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	type pair struct {
		rec ArtistRecord
		ts  string
	}
	var matched []pair
	for _, a := range artists {
		if ts, ok := starredMap[ArtistMetaKey(a.Name)]; ok {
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
	starredMap, err := s.GetStarredKeyMap(username, "album")
	if err != nil || len(starredMap) == 0 {
		return nil, err
	}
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
	allAlbums, err := scanAlbums(rows)
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec AlbumRecord
		ts  string
	}
	var matched []pair
	for _, a := range allAlbums {
		if ts, ok := starredMap[AlbumMetaKey(a.Name, a.ArtistName, a.Year)]; ok {
			matched = append(matched, pair{rec: a, ts: ts})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].ts != matched[j].ts {
			return matched[i].ts > matched[j].ts
		}
		return strings.ToLower(matched[i].rec.Name) < strings.ToLower(matched[j].rec.Name)
	})
	if offset > 0 {
		if offset >= len(matched) {
			return nil, nil
		}
		matched = matched[offset:]
	}
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]AlbumRecord, len(matched))
	for i, p := range matched {
		out[i] = p.rec
	}
	return out, nil
}

func (s *Store) ListStarredSongs(username string) ([]SongRecord, error) {
	starredMap, err := s.GetStarredKeyMap(username, "song")
	if err != nil || len(starredMap) == 0 {
		return nil, err
	}
	songByKey, err := s.loadSongIndexByMetaKey()
	if err != nil {
		return nil, err
	}
	type pair struct {
		rec SongRecord
		ts  string
	}
	var matched []pair
	for k, ts := range starredMap {
		if sg, ok := songByKey[k]; ok {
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

func (s *Store) resolveItemMeta(itemType string, id int64) (key, title, album, artist string, year int, ok bool, err error) {
	switch itemType {
	case "song":
		sg, err := s.GetSongByID(id)
		if err != nil || sg == nil {
			return "", "", "", "", 0, false, err
		}
		return SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year), sg.Title, sg.Album, sg.Artist, sg.Year, true, nil
	case "album":
		al, err := s.GetAlbumByID(id)
		if err != nil || al == nil {
			return "", "", "", "", 0, false, err
		}
		return AlbumMetaKey(al.Name, al.ArtistName, al.Year), "", al.Name, al.ArtistName, al.Year, true, nil
	case "artist":
		ar, err := s.GetArtistByID(id)
		if err != nil || ar == nil {
			return "", "", "", "", 0, false, err
		}
		return ArtistMetaKey(ar.Name), "", "", ar.Name, 0, true, nil
	default:
		return "", "", "", "", 0, false, nil
	}
}

func (s *Store) loadSongIndexByMetaKey() (map[string]SongRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, album_id, artist_id, source_path, cue_index,
		       track_no, disc_no, title, artist, album, album_artist,
		       year, genre, duration_sec, start_sec, end_sec,
		       is_cue_track, suffix, bit_rate, sample_rate, channels,
		       size_bytes, content_type, file_mtime, created_at
		FROM songs
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	songs, err := scanSongs(rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]SongRecord, len(songs))
	for _, sg := range songs {
		k := SongMetaKey(sg.Title, sg.Album, sg.Artist, sg.Year)
		if _, exists := out[k]; !exists {
			out[k] = sg
		}
	}
	return out, nil
}

// migrateLegacyUserTables performs a best-effort one-time migration of bookmarks/starred/ratings
// from older library.db files into the separate user.db keyed by metadata.
func (s *Store) migrateLegacyUserTables() {
	var userBMCount int
	if err := s.UserDB.QueryRow(`SELECT COUNT(*) FROM bookmarks`).Scan(&userBMCount); err == nil && userBMCount == 0 {
		rows, err := s.DB.Query(`
			SELECT b.username, s.title, s.album, s.artist, s.year, b.position_ms, b.comment, b.created_at, b.changed_at
			FROM bookmarks b
			JOIN songs s ON s.id = b.song_id
		`)
		if err == nil {
			migrated := 0
			for rows.Next() {
				var u, title, album, artist, comment, createdAt, changedAt string
				var year int
				var pos int64
				if err := rows.Scan(&u, &title, &album, &artist, &year, &pos, &comment, &createdAt, &changedAt); err == nil {
					key := SongMetaKey(title, album, artist, year)
					if _, err := s.UserDB.Exec(`
						INSERT OR IGNORE INTO bookmarks (username, song_key, title, album, artist, year, position_ms, comment, created_at, changed_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					`, u, key, title, album, artist, year, pos, comment, createdAt, changedAt); err == nil {
						migrated++
					}
				}
			}
			rows.Close()
			if migrated > 0 {
				slog.Info("migrated legacy bookmarks to user.db", "count", migrated)
			}
		}
	}
}
