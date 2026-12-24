package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"log/slog"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// NormalizeMeta applies Unicode NFKC normalization (unifying full-width/half-width),
// lowercases, and collapses whitespace so cross-client/tag formatting differences match reliably.
func NormalizeMeta(s string) string {
	s = norm.NFKC.String(s)
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

func newUID(prefix string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *Store) relPath(fullPath string) string {
	if fullPath == "" {
		return ""
	}
	cleaned := filepath.ToSlash(filepath.Clean(fullPath))
	if root := strings.TrimSpace(s.MediaRoot); root != "" {
		rClean := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/")
		if strings.HasPrefix(cleaned, rClean+"/") {
			return strings.TrimPrefix(cleaned, rClean+"/")
		}
		if cleaned == rClean {
			return ""
		}
	}
	return cleaned
}

// fullPathFromRel reconstructs the candidate source_path stored in library.db from a user_tracks rel_path.
func (s *Store) fullPathFromRel(rel string) string {
	if rel == "" {
		return ""
	}
	if root := strings.TrimSpace(s.MediaRoot); root != "" {
		rClean := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/")
		if strings.HasPrefix(rel, rClean+"/") || rel == rClean {
			return filepath.FromSlash(rel)
		}
		return filepath.FromSlash(rClean + "/" + strings.TrimPrefix(rel, "/"))
	}
	return filepath.FromSlash(rel)
}

type userTrackRow struct {
	TrackUID    string
	MBID        string
	ContentFP   string
	RelPath     string
	CueIndex    int
	NormTitle   string
	NormAlbum   string
	NormArtist  string
	Title       string
	Album       string
	Artist      string
	Year        int
	DurationSec float64
	DiscNo      int
	TrackNo     int
}

type userAlbumRow struct {
	AlbumUID   string
	MBID       string
	RelDir     string
	CoverHash  string
	NormName   string
	NormArtist string
	Name       string
	ArtistName string
	Year       int
}

type userArtistRow struct {
	ArtistUID string
	MBID      string
	NormName  string
	Name      string
}

type trackIndex struct {
	rows       []*userTrackRow
	byUID      map[string]*userTrackRow
	byMBID     map[string]*userTrackRow
	byFP       map[string]*userTrackRow
	byPathCue  map[string]*userTrackRow
	byNormMeta map[string][]*userTrackRow
}

func pathCueKey(relPath string, cueIndex int) string {
	return relPath + "\x00" + strconv.Itoa(cueIndex)
}

func normTrackMetaKey(normTitle, normAlbum, normArtist string) string {
	return normTitle + "\x00" + normAlbum + "\x00" + normArtist
}

func (s *Store) loadUserTrackIndex() (*trackIndex, error) {
	rows, err := s.UserDB.Query(`
		SELECT track_uid, mbid, content_fp, rel_path, cue_index,
		       norm_title, norm_album, norm_artist,
		       title, album, artist, year, duration_sec, disc_no, track_no
		FROM user_tracks
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	idx := &trackIndex{
		byUID:      make(map[string]*userTrackRow),
		byMBID:     make(map[string]*userTrackRow),
		byFP:       make(map[string]*userTrackRow),
		byPathCue:  make(map[string]*userTrackRow),
		byNormMeta: make(map[string][]*userTrackRow),
	}
	for rows.Next() {
		r := &userTrackRow{}
		if err := rows.Scan(
			&r.TrackUID, &r.MBID, &r.ContentFP, &r.RelPath, &r.CueIndex,
			&r.NormTitle, &r.NormAlbum, &r.NormArtist,
			&r.Title, &r.Album, &r.Artist, &r.Year, &r.DurationSec, &r.DiscNo, &r.TrackNo,
		); err != nil {
			return nil, err
		}
		idx.add(r)
	}
	return idx, rows.Err()
}

func (idx *trackIndex) add(r *userTrackRow) {
	idx.rows = append(idx.rows, r)
	idx.byUID[r.TrackUID] = r
	if r.MBID != "" {
		idx.byMBID[r.MBID] = r
	}
	if r.ContentFP != "" {
		idx.byFP[r.ContentFP] = r
	}
	if r.RelPath != "" {
		idx.byPathCue[pathCueKey(r.RelPath, r.CueIndex)] = r
	}
	mk := normTrackMetaKey(r.NormTitle, r.NormAlbum, r.NormArtist)
	idx.byNormMeta[mk] = append(idx.byNormMeta[mk], r)
}

// matchSong runs the 4-level cascade: MBID -> ContentFP -> (rel_path, cue_index) -> unique NFKC metadata + duration (±2s).
func (idx *trackIndex) matchSong(relPath string, sg SongRecord) *userTrackRow {
	if sg.MBID != "" {
		if r, ok := idx.byMBID[sg.MBID]; ok {
			return r
		}
	}
	if sg.ContentFP != "" {
		if r, ok := idx.byFP[sg.ContentFP]; ok {
			return r
		}
	}
	if relPath != "" {
		if r, ok := idx.byPathCue[pathCueKey(relPath, sg.CueIndex)]; ok {
			return r
		}
	}
	nt := NormalizeMeta(sg.Title)
	na := NormalizeMeta(sg.Album)
	nar := NormalizeMeta(sg.Artist)
	cands := idx.byNormMeta[normTrackMetaKey(nt, na, nar)]
	if len(cands) == 0 {
		return nil
	}
	var matched []*userTrackRow
	for _, c := range cands {
		if sg.DurationSec > 0 && c.DurationSec > 0 {
			if math.Abs(sg.DurationSec-c.DurationSec) > 2.0 {
				continue
			}
		}
		matched = append(matched, c)
	}
	// Only auto-bind on unique match to prevent colliding same-name / Live / Remaster tracks.
	if len(matched) == 1 {
		return matched[0]
	}
	// Tie-break by exact (disc_no, track_no, year) if still ambiguous.
	if len(matched) > 1 {
		var exact []*userTrackRow
		for _, c := range matched {
			if c.DiscNo == sg.DiscNo && c.TrackNo == sg.TrackNo && (c.Year == sg.Year || c.Year == 0 || sg.Year == 0) {
				exact = append(exact, c)
			}
		}
		if len(exact) == 1 {
			return exact[0]
		}
	}
	return nil
}

func (s *Store) healUserTrackIfNeeded(r *userTrackRow, relPath string, sg SongRecord) {
	if !s.prepareUserTrackHeal(r, relPath, sg) {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.UserDB.Exec(`
		UPDATE user_tracks SET
			mbid = ?, content_fp = ?, rel_path = ?, cue_index = ?,
			norm_title = ?, norm_album = ?, norm_artist = ?,
			title = ?, album = ?, artist = ?, year = ?,
			duration_sec = ?, disc_no = ?, track_no = ?, updated_at = ?
		WHERE track_uid = ?
	`, r.MBID, r.ContentFP, r.RelPath, r.CueIndex,
		r.NormTitle, r.NormAlbum, r.NormArtist,
		r.Title, r.Album, r.Artist, r.Year,
		r.DurationSec, r.DiscNo, r.TrackNo, now, r.TrackUID); err != nil {
		slog.Warn("user_tracks self-heal update failed", "track_uid", r.TrackUID, "rel_path", relPath, "err", err)
	}
}

func (s *Store) prepareUserTrackHeal(r *userTrackRow, relPath string, sg SongRecord) bool {
	nt := NormalizeMeta(sg.Title)
	na := NormalizeMeta(sg.Album)
	nar := NormalizeMeta(sg.Artist)
	newMBID := sg.MBID
	if newMBID == "" {
		newMBID = r.MBID
	}
	newFP := sg.ContentFP
	if newFP == "" {
		newFP = r.ContentFP
	}
	if r.MBID == newMBID && r.ContentFP == newFP && r.RelPath == relPath && r.CueIndex == sg.CueIndex &&
		r.NormTitle == nt && r.NormAlbum == na && r.NormArtist == nar &&
		r.Title == sg.Title && r.Album == sg.Album && r.Artist == sg.Artist &&
		r.Year == sg.Year && math.Abs(r.DurationSec-sg.DurationSec) < 0.5 &&
		r.DiscNo == sg.DiscNo && r.TrackNo == sg.TrackNo {
		return false
	}
	r.MBID = newMBID
	r.ContentFP = newFP
	r.RelPath = relPath
	r.CueIndex = sg.CueIndex
	r.NormTitle = nt
	r.NormAlbum = na
	r.NormArtist = nar
	r.Title = sg.Title
	r.Album = sg.Album
	r.Artist = sg.Artist
	r.Year = sg.Year
	r.DurationSec = sg.DurationSec
	r.DiscNo = sg.DiscNo
	r.TrackNo = sg.TrackNo
	return true
}

func (s *Store) flushUserTrackHeals(heals []*userTrackRow) {
	if len(heals) == 0 {
		return
	}
	tx, err := s.UserDB.Begin()
	if err != nil {
		slog.Warn("user_tracks batch self-heal begin failed", "count", len(heals), "err", err)
		return
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		UPDATE user_tracks SET
			mbid = ?, content_fp = ?, rel_path = ?, cue_index = ?,
			norm_title = ?, norm_album = ?, norm_artist = ?,
			title = ?, album = ?, artist = ?, year = ?,
			duration_sec = ?, disc_no = ?, track_no = ?, updated_at = ?
		WHERE track_uid = ?
	`)
	if err != nil {
		slog.Warn("user_tracks batch self-heal prepare failed", "count", len(heals), "err", err)
		return
	}
	defer stmt.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range heals {
		if _, err := stmt.Exec(
			r.MBID, r.ContentFP, r.RelPath, r.CueIndex,
			r.NormTitle, r.NormAlbum, r.NormArtist,
			r.Title, r.Album, r.Artist, r.Year,
			r.DurationSec, r.DiscNo, r.TrackNo, now, r.TrackUID,
		); err != nil {
			slog.Warn("user_tracks batch self-heal exec failed", "track_uid", r.TrackUID, "err", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		slog.Warn("user_tracks batch self-heal commit failed", "count", len(heals), "err", err)
	}
}

const userTrackSelectCols = `track_uid, mbid, content_fp, rel_path, cue_index,
	norm_title, norm_album, norm_artist,
	title, album, artist, year, duration_sec, disc_no, track_no`

func scanUserTrackRow(scanner interface{ Scan(...any) error }) (*userTrackRow, error) {
	r := &userTrackRow{}
	if err := scanner.Scan(
		&r.TrackUID, &r.MBID, &r.ContentFP, &r.RelPath, &r.CueIndex,
		&r.NormTitle, &r.NormAlbum, &r.NormArtist,
		&r.Title, &r.Album, &r.Artist, &r.Year, &r.DurationSec, &r.DiscNo, &r.TrackNo,
	); err != nil {
		return nil, err
	}
	return r, nil
}

// lookupUserTrackRow runs the 4-level cascade against user_tracks using SQLite indexes
// (idx_user_tracks_mbid -> idx_user_tracks_fp -> idx_user_tracks_path -> idx_user_tracks_norm)
// without loading the entire user_tracks table.
func (s *Store) lookupUserTrackRow(rp string, sg SongRecord) (*userTrackRow, error) {
	if sg.MBID != "" {
		r, err := scanUserTrackRow(s.UserDB.QueryRow(
			`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE mbid = ? LIMIT 1`, sg.MBID,
		))
		if err == nil {
			return r, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	if sg.ContentFP != "" {
		r, err := scanUserTrackRow(s.UserDB.QueryRow(
			`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE content_fp = ? LIMIT 1`, sg.ContentFP,
		))
		if err == nil {
			return r, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	if rp != "" {
		r, err := scanUserTrackRow(s.UserDB.QueryRow(
			`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE rel_path = ? AND cue_index = ? LIMIT 1`, rp, sg.CueIndex,
		))
		if err == nil {
			return r, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	nt := NormalizeMeta(sg.Title)
	na := NormalizeMeta(sg.Album)
	nar := NormalizeMeta(sg.Artist)
	rows, err := s.UserDB.Query(
		`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE norm_title = ? AND norm_album = ? AND norm_artist = ?`,
		nt, na, nar,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cands []*userTrackRow
	for rows.Next() {
		r, err := scanUserTrackRow(rows)
		if err != nil {
			return nil, err
		}
		cands = append(cands, r)
	}
	if err := rows.Err(); err != nil || len(cands) == 0 {
		return nil, err
	}
	var matched []*userTrackRow
	for _, c := range cands {
		if sg.DurationSec > 0 && c.DurationSec > 0 && math.Abs(sg.DurationSec-c.DurationSec) > 2.0 {
			continue
		}
		matched = append(matched, c)
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	if len(matched) > 1 {
		var exact []*userTrackRow
		for _, c := range matched {
			if c.DiscNo == sg.DiscNo && c.TrackNo == sg.TrackNo && (c.Year == sg.Year || c.Year == 0 || sg.Year == 0) {
				exact = append(exact, c)
			}
		}
		if len(exact) == 1 {
			return exact[0], nil
		}
	}
	return nil, nil
}

// ResolveOrCreateTrackUID returns the stable track_uid for a song in library.db,
// using indexed SQL lookups and self-healing drifted signals only when create==true.
func (s *Store) ResolveOrCreateTrackUID(sg SongRecord, create bool) (string, error) {
	rp := s.relPath(sg.SourcePath)
	r, err := s.lookupUserTrackRow(rp, sg)
	if err != nil {
		return "", err
	}
	if r != nil {
		if create {
			s.healUserTrackIfNeeded(r, rp, sg)
		}
		return r.TrackUID, nil
	}
	if !create {
		return "", nil
	}
	return s.insertUserTrackRow(rp, sg)
}

func (s *Store) insertUserTrackRow(rp string, sg SongRecord) (string, error) {
	uid := newUID("t")
	now := time.Now().UTC().Format(time.RFC3339)
	r := &userTrackRow{
		TrackUID:    uid,
		MBID:        sg.MBID,
		ContentFP:   sg.ContentFP,
		RelPath:     rp,
		CueIndex:    sg.CueIndex,
		NormTitle:   NormalizeMeta(sg.Title),
		NormAlbum:   NormalizeMeta(sg.Album),
		NormArtist:  NormalizeMeta(sg.Artist),
		Title:       sg.Title,
		Album:       sg.Album,
		Artist:      sg.Artist,
		Year:        sg.Year,
		DurationSec: sg.DurationSec,
		DiscNo:      sg.DiscNo,
		TrackNo:     sg.TrackNo,
	}
	if _, err := s.UserDB.Exec(`
		INSERT INTO user_tracks (
			track_uid, mbid, content_fp, rel_path, cue_index,
			norm_title, norm_album, norm_artist,
			title, album, artist, year, duration_sec, disc_no, track_no,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.TrackUID, r.MBID, r.ContentFP, r.RelPath, r.CueIndex,
		r.NormTitle, r.NormAlbum, r.NormArtist,
		r.Title, r.Album, r.Artist, r.Year, r.DurationSec, r.DiscNo, r.TrackNo,
		now, now); err != nil {
		return "", err
	}
	return uid, nil
}

func (s *Store) resolveTrackUIDWithIndex(idx *trackIndex, sg SongRecord, create bool) (string, error) {
	rp := s.relPath(sg.SourcePath)
	if r := idx.matchSong(rp, sg); r != nil {
		s.healUserTrackIfNeeded(r, rp, sg)
		return r.TrackUID, nil
	}
	if !create {
		return "", nil
	}
	uid := newUID("t")
	now := time.Now().UTC().Format(time.RFC3339)
	r := &userTrackRow{
		TrackUID:    uid,
		MBID:        sg.MBID,
		ContentFP:   sg.ContentFP,
		RelPath:     rp,
		CueIndex:    sg.CueIndex,
		NormTitle:   NormalizeMeta(sg.Title),
		NormAlbum:   NormalizeMeta(sg.Album),
		NormArtist:  NormalizeMeta(sg.Artist),
		Title:       sg.Title,
		Album:       sg.Album,
		Artist:      sg.Artist,
		Year:        sg.Year,
		DurationSec: sg.DurationSec,
		DiscNo:      sg.DiscNo,
		TrackNo:     sg.TrackNo,
	}
	if _, err := s.UserDB.Exec(`
		INSERT INTO user_tracks (
			track_uid, mbid, content_fp, rel_path, cue_index,
			norm_title, norm_album, norm_artist,
			title, album, artist, year, duration_sec, disc_no, track_no,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.TrackUID, r.MBID, r.ContentFP, r.RelPath, r.CueIndex,
		r.NormTitle, r.NormAlbum, r.NormArtist,
		r.Title, r.Album, r.Artist, r.Year, r.DurationSec, r.DiscNo, r.TrackNo,
		now, now); err != nil {
		return "", err
	}
	idx.add(r)
	return uid, nil
}

// resolveLibraryTracks builds both song_id -> track_uid and track_uid -> SongRecord maps for all current library songs.
// Read-only: does not write self-heal updates to user.db (use HealUserIdentities after scans).
func (s *Store) resolveLibraryTracks() (songIDToUID map[int64]string, uidToSong map[string]SongRecord, err error) {
	idx, err := s.loadUserTrackIndex()
	if err != nil {
		return nil, nil, err
	}
	if len(idx.rows) == 0 {
		return map[int64]string{}, map[string]SongRecord{}, nil
	}
	songs, err := s.loadAllLibrarySongs()
	if err != nil {
		return nil, nil, err
	}
	songIDToUID = make(map[int64]string, len(idx.rows))
	uidToSong = make(map[string]SongRecord, len(idx.rows))
	for _, sg := range songs {
		rp := s.relPath(sg.SourcePath)
		if r := idx.matchSong(rp, sg); r != nil {
			songIDToUID[sg.ID] = r.TrackUID
			if _, exists := uidToSong[r.TrackUID]; !exists {
				uidToSong[r.TrackUID] = sg
			}
		}
	}
	return songIDToUID, uidToSong, nil
}

// resolveTrackUIDsToSongs resolves a specific set of track_uids into current library.db SongRecords
// using indexed lookups (source_path -> mbid -> content_fp) and only falling back to full scan for drifted rows.
func (s *Store) resolveTrackUIDsToSongs(uids []string) (map[string]SongRecord, error) {
	out := make(map[string]SongRecord, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	seen := make(map[string]struct{}, len(uids))
	unique := make([]string, 0, len(uids))
	for _, u := range uids {
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		unique = append(unique, u)
	}
	if len(unique) == 0 {
		return out, nil
	}

	// 1. Load only the requested user_tracks rows.
	utRows := make(map[string]*userTrackRow, len(unique))
	for start := 0; start < len(unique); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		args := make([]any, len(chunk))
		for i, u := range chunk {
			args[i] = u
		}
		rows, err := s.UserDB.Query(
			`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE track_uid IN (`+makePlaceholders(len(chunk))+`)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r, err := scanUserTrackRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			utRows[r.TrackUID] = r
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if len(utRows) == 0 {
		return out, nil
	}

	// 2. Fast path: query library.db songs by candidate source_path (hits idx_songs_source_path).
	pathSet := make(map[string]struct{}, len(utRows))
	var paths []string
	for _, r := range utRows {
		if r.RelPath == "" {
			continue
		}
		for _, p := range []string{s.fullPathFromRel(r.RelPath), r.RelPath} {
			if p == "" {
				continue
			}
			if _, ok := pathSet[p]; !ok {
				pathSet[p] = struct{}{}
				paths = append(paths, p)
			}
		}
	}
	songsByPathCue := make(map[string]SongRecord, len(utRows))
	for start := 0; start < len(paths); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(paths) {
			end = len(paths)
		}
		chunk := paths[start:end]
		args := make([]any, len(chunk))
		for i, p := range chunk {
			args[i] = p
		}
		rows, err := s.DB.Query(`
			SELECT id, album_id, artist_id, source_path, cue_index,
			       track_no, disc_no, title, artist, album, album_artist,
			       year, genre, duration_sec, start_sec, end_sec,
			       is_cue_track, suffix, bit_rate, sample_rate, channels,
			       size_bytes, content_type, file_mtime, created_at, content_fp, mbid
			FROM songs
			WHERE source_path IN (`+makePlaceholders(len(chunk))+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		batch, err := scanSongs(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, sg := range batch {
			songsByPathCue[pathCueKey(s.relPath(sg.SourcePath), sg.CueIndex)] = sg
		}
	}

	var unresolved []*userTrackRow
	for _, r := range utRows {
		if r.RelPath != "" {
			if sg, ok := songsByPathCue[pathCueKey(r.RelPath, r.CueIndex)]; ok {
				out[r.TrackUID] = sg
				continue
			}
		}
		unresolved = append(unresolved, r)
	}
	if len(unresolved) == 0 {
		return out, nil
	}

	// 3. Secondary indexed fallback: mbid / content_fp for moved/renamed files.
	var mbids, fps []string
	mbidSeen := make(map[string]struct{})
	fpSeen := make(map[string]struct{})
	for _, r := range unresolved {
		if r.MBID != "" {
			if _, ok := mbidSeen[r.MBID]; !ok {
				mbidSeen[r.MBID] = struct{}{}
				mbids = append(mbids, r.MBID)
			}
		}
		if r.ContentFP != "" {
			if _, ok := fpSeen[r.ContentFP]; !ok {
				fpSeen[r.ContentFP] = struct{}{}
				fps = append(fps, r.ContentFP)
			}
		}
	}
	songsByMBID := make(map[string]SongRecord)
	for start := 0; start < len(mbids); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(mbids) {
			end = len(mbids)
		}
		chunk := mbids[start:end]
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		rows, err := s.DB.Query(`
			SELECT id, album_id, artist_id, source_path, cue_index,
			       track_no, disc_no, title, artist, album, album_artist,
			       year, genre, duration_sec, start_sec, end_sec,
			       is_cue_track, suffix, bit_rate, sample_rate, channels,
			       size_bytes, content_type, file_mtime, created_at, content_fp, mbid
			FROM songs WHERE mbid IN (`+makePlaceholders(len(chunk))+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		batch, err := scanSongs(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, sg := range batch {
			if sg.MBID != "" {
				songsByMBID[sg.MBID] = sg
			}
		}
	}
	songsByFP := make(map[string]SongRecord)
	for start := 0; start < len(fps); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(fps) {
			end = len(fps)
		}
		chunk := fps[start:end]
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		rows, err := s.DB.Query(`
			SELECT id, album_id, artist_id, source_path, cue_index,
			       track_no, disc_no, title, artist, album, album_artist,
			       year, genre, duration_sec, start_sec, end_sec,
			       is_cue_track, suffix, bit_rate, sample_rate, channels,
			       size_bytes, content_type, file_mtime, created_at, content_fp, mbid
			FROM songs WHERE content_fp IN (`+makePlaceholders(len(chunk))+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		batch, err := scanSongs(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, sg := range batch {
			if sg.ContentFP != "" {
				songsByFP[sg.ContentFP] = sg
			}
		}
	}

	stillUnresolved := false
	for _, r := range unresolved {
		if r.MBID != "" {
			if sg, ok := songsByMBID[r.MBID]; ok {
				out[r.TrackUID] = sg
				continue
			}
		}
		if r.ContentFP != "" {
			if sg, ok := songsByFP[r.ContentFP]; ok {
				out[r.TrackUID] = sg
				continue
			}
		}
		stillUnresolved = true
	}
	if !stillUnresolved {
		return out, nil
	}

	// 4. Final fallback for metadata-only matches (e.g. legacy migrated rows without path/fp/mbid).
	_, fullMap, err := s.resolveLibraryTracks()
	if err != nil {
		return nil, err
	}
	for _, r := range unresolved {
		if _, ok := out[r.TrackUID]; ok {
			continue
		}
		if sg, ok := fullMap[r.TrackUID]; ok {
			out[r.TrackUID] = sg
		}
	}
	return out, nil
}

func (s *Store) loadAllLibrarySongs() ([]SongRecord, error) {
	rows, err := s.DB.Query(`
		SELECT id, album_id, artist_id, source_path, cue_index,
		       track_no, disc_no, title, artist, album, album_artist,
		       year, genre, duration_sec, start_sec, end_sec,
		       is_cue_track, suffix, bit_rate, sample_rate, channels,
		       size_bytes, content_type, file_mtime, created_at, content_fp, mbid
		FROM songs
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSongs(rows)
}

// --- Album Identity Registry ---

type albumIndex struct {
	rows       []*userAlbumRow
	byDirCover map[string]*userAlbumRow
	byDirName  map[string]*userAlbumRow
	byCover    map[string][]*userAlbumRow
	byNormMeta map[string][]*userAlbumRow
}

func (s *Store) loadUserAlbumIndex() (*albumIndex, error) {
	rows, err := s.UserDB.Query(`
		SELECT album_uid, mbid, rel_dir, cover_hash, norm_name, norm_artist, name, artist_name, year
		FROM user_albums
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	idx := &albumIndex{
		byDirCover: make(map[string]*userAlbumRow),
		byDirName:  make(map[string]*userAlbumRow),
		byCover:    make(map[string][]*userAlbumRow),
		byNormMeta: make(map[string][]*userAlbumRow),
	}
	for rows.Next() {
		r := &userAlbumRow{}
		if err := rows.Scan(&r.AlbumUID, &r.MBID, &r.RelDir, &r.CoverHash, &r.NormName, &r.NormArtist, &r.Name, &r.ArtistName, &r.Year); err != nil {
			return nil, err
		}
		idx.add(r)
	}
	return idx, rows.Err()
}

func (idx *albumIndex) add(r *userAlbumRow) {
	idx.rows = append(idx.rows, r)
	if r.RelDir != "" && r.CoverHash != "" {
		idx.byDirCover[r.RelDir+"\x00"+r.CoverHash] = r
	}
	if r.RelDir != "" {
		idx.byDirName[r.RelDir+"\x00"+r.NormName] = r
	}
	if r.CoverHash != "" {
		idx.byCover[r.CoverHash] = append(idx.byCover[r.CoverHash], r)
	}
	mk := r.NormName + "\x00" + r.NormArtist
	idx.byNormMeta[mk] = append(idx.byNormMeta[mk], r)
}

func (idx *albumIndex) matchAlbum(relDir string, a AlbumRecord) *userAlbumRow {
	nn := NormalizeMeta(a.Name)
	na := NormalizeMeta(a.ArtistName)
	if relDir != "" && a.CoverHash != "" {
		if r, ok := idx.byDirCover[relDir+"\x00"+a.CoverHash]; ok {
			return r
		}
	}
	if relDir != "" {
		if r, ok := idx.byDirName[relDir+"\x00"+nn]; ok {
			return r
		}
	}
	if a.CoverHash != "" && len(idx.byCover[a.CoverHash]) == 1 {
		return idx.byCover[a.CoverHash][0]
	}
	cands := idx.byNormMeta[nn+"\x00"+na]
	if len(cands) == 1 {
		return cands[0]
	}
	if len(cands) > 1 {
		var exact []*userAlbumRow
		for _, c := range cands {
			if c.Year == a.Year {
				exact = append(exact, c)
			}
		}
		if len(exact) == 1 {
			return exact[0]
		}
	}
	return nil
}

func (s *Store) prepareUserAlbumHeal(r *userAlbumRow, relDir string, a AlbumRecord) bool {
	nn := NormalizeMeta(a.Name)
	na := NormalizeMeta(a.ArtistName)
	ch := a.CoverHash
	if ch == "" {
		ch = r.CoverHash
	}
	if r.RelDir == relDir && r.CoverHash == ch && r.NormName == nn && r.NormArtist == na &&
		r.Name == a.Name && r.ArtistName == a.ArtistName && r.Year == a.Year {
		return false
	}
	r.RelDir = relDir
	r.CoverHash = ch
	r.NormName = nn
	r.NormArtist = na
	r.Name = a.Name
	r.ArtistName = a.ArtistName
	r.Year = a.Year
	return true
}

func (s *Store) healUserAlbumIfNeeded(r *userAlbumRow, relDir string, a AlbumRecord) {
	if !s.prepareUserAlbumHeal(r, relDir, a) {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.UserDB.Exec(`
		UPDATE user_albums SET
			rel_dir = ?, cover_hash = ?, norm_name = ?, norm_artist = ?,
			name = ?, artist_name = ?, year = ?, updated_at = ?
		WHERE album_uid = ?
	`, r.RelDir, r.CoverHash, r.NormName, r.NormArtist, r.Name, r.ArtistName, r.Year, now, r.AlbumUID); err != nil {
		slog.Warn("user_albums self-heal update failed", "album_uid", r.AlbumUID, "rel_dir", relDir, "err", err)
	}
}

func (s *Store) flushUserAlbumHeals(heals []*userAlbumRow) {
	if len(heals) == 0 {
		return
	}
	tx, err := s.UserDB.Begin()
	if err != nil {
		slog.Warn("user_albums batch self-heal begin failed", "count", len(heals), "err", err)
		return
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
		UPDATE user_albums SET
			rel_dir = ?, cover_hash = ?, norm_name = ?, norm_artist = ?,
			name = ?, artist_name = ?, year = ?, updated_at = ?
		WHERE album_uid = ?
	`)
	if err != nil {
		slog.Warn("user_albums batch self-heal prepare failed", "count", len(heals), "err", err)
		return
	}
	defer stmt.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range heals {
		if _, err := stmt.Exec(r.RelDir, r.CoverHash, r.NormName, r.NormArtist, r.Name, r.ArtistName, r.Year, now, r.AlbumUID); err != nil {
			slog.Warn("user_albums batch self-heal exec failed", "album_uid", r.AlbumUID, "err", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		slog.Warn("user_albums batch self-heal commit failed", "count", len(heals), "err", err)
	}
}

const userAlbumSelectCols = `album_uid, mbid, rel_dir, cover_hash, norm_name, norm_artist, name, artist_name, year`

func scanUserAlbumRow(scanner interface{ Scan(...any) error }) (*userAlbumRow, error) {
	r := &userAlbumRow{}
	if err := scanner.Scan(&r.AlbumUID, &r.MBID, &r.RelDir, &r.CoverHash, &r.NormName, &r.NormArtist, &r.Name, &r.ArtistName, &r.Year); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) lookupUserAlbumRow(rd string, a AlbumRecord) (*userAlbumRow, error) {
	nn := NormalizeMeta(a.Name)
	na := NormalizeMeta(a.ArtistName)
	if rd != "" && a.CoverHash != "" {
		r, err := scanUserAlbumRow(s.UserDB.QueryRow(
			`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE rel_dir = ? AND cover_hash = ? LIMIT 1`, rd, a.CoverHash,
		))
		if err == nil {
			return r, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	if rd != "" {
		r, err := scanUserAlbumRow(s.UserDB.QueryRow(
			`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE rel_dir = ? AND norm_name = ? LIMIT 1`, rd, nn,
		))
		if err == nil {
			return r, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	if a.CoverHash != "" {
		rows, err := s.UserDB.Query(
			`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE cover_hash = ? LIMIT 2`, a.CoverHash,
		)
		if err != nil {
			return nil, err
		}
		var cands []*userAlbumRow
		for rows.Next() {
			r, err := scanUserAlbumRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			cands = append(cands, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(cands) == 1 {
			return cands[0], nil
		}
	}
	rows, err := s.UserDB.Query(
		`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE norm_name = ? AND norm_artist = ?`, nn, na,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cands []*userAlbumRow
	for rows.Next() {
		r, err := scanUserAlbumRow(rows)
		if err != nil {
			return nil, err
		}
		cands = append(cands, r)
	}
	if err := rows.Err(); err != nil || len(cands) == 0 {
		return nil, err
	}
	if len(cands) == 1 {
		return cands[0], nil
	}
	var exact []*userAlbumRow
	for _, c := range cands {
		if c.Year == a.Year {
			exact = append(exact, c)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	return nil, nil
}

func (s *Store) resolveAlbumUID(a AlbumRecord, create bool) (string, error) {
	rd := s.relPath(a.DirPath)
	r, err := s.lookupUserAlbumRow(rd, a)
	if err != nil {
		return "", err
	}
	if r != nil {
		if create {
			s.healUserAlbumIfNeeded(r, rd, a)
		}
		return r.AlbumUID, nil
	}
	if !create {
		return "", nil
	}
	uid := newUID("a")
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.UserDB.Exec(`
		INSERT INTO user_albums (album_uid, mbid, rel_dir, cover_hash, norm_name, norm_artist, name, artist_name, year, created_at, updated_at)
		VALUES (?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, uid, rd, a.CoverHash, NormalizeMeta(a.Name), NormalizeMeta(a.ArtistName), a.Name, a.ArtistName, a.Year, now, now); err != nil {
		return "", err
	}
	return uid, nil
}

func (s *Store) resolveAlbumUIDWithIndex(idx *albumIndex, a AlbumRecord, create bool) (string, error) {
	rd := s.relPath(a.DirPath)
	if r := idx.matchAlbum(rd, a); r != nil {
		s.healUserAlbumIfNeeded(r, rd, a)
		return r.AlbumUID, nil
	}
	if !create {
		return "", nil
	}
	uid := newUID("a")
	now := time.Now().UTC().Format(time.RFC3339)
	r := &userAlbumRow{
		AlbumUID:   uid,
		RelDir:     rd,
		CoverHash:  a.CoverHash,
		NormName:   NormalizeMeta(a.Name),
		NormArtist: NormalizeMeta(a.ArtistName),
		Name:       a.Name,
		ArtistName: a.ArtistName,
		Year:       a.Year,
	}
	if _, err := s.UserDB.Exec(`
		INSERT INTO user_albums (album_uid, mbid, rel_dir, cover_hash, norm_name, norm_artist, name, artist_name, year, created_at, updated_at)
		VALUES (?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.AlbumUID, r.RelDir, r.CoverHash, r.NormName, r.NormArtist, r.Name, r.ArtistName, r.Year, now, now); err != nil {
		return "", err
	}
	idx.add(r)
	return uid, nil
}

// resolveLibraryAlbums is read-only (no self-heal writes on request paths).
func (s *Store) resolveLibraryAlbums() (albumIDToUID map[int64]string, uidToAlbum map[string]AlbumRecord, err error) {
	idx, err := s.loadUserAlbumIndex()
	if err != nil {
		return nil, nil, err
	}
	if len(idx.rows) == 0 {
		return map[int64]string{}, map[string]AlbumRecord{}, nil
	}
	albums, err := s.loadAllAlbums()
	if err != nil {
		return nil, nil, err
	}
	albumIDToUID = make(map[int64]string, len(idx.rows))
	uidToAlbum = make(map[string]AlbumRecord, len(idx.rows))
	for _, a := range albums {
		rd := s.relPath(a.DirPath)
		if r := idx.matchAlbum(rd, a); r != nil {
			albumIDToUID[a.ID] = r.AlbumUID
			if _, exists := uidToAlbum[r.AlbumUID]; !exists {
				uidToAlbum[r.AlbumUID] = a
			}
		}
	}
	return albumIDToUID, uidToAlbum, nil
}

func (s *Store) resolveAlbumUIDsToAlbums(uids []string) (map[string]AlbumRecord, error) {
	out := make(map[string]AlbumRecord, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	seen := make(map[string]struct{}, len(uids))
	unique := make([]string, 0, len(uids))
	for _, u := range uids {
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		unique = append(unique, u)
	}
	if len(unique) == 0 {
		return out, nil
	}
	uaRows := make(map[string]*userAlbumRow, len(unique))
	for start := 0; start < len(unique); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		args := make([]any, len(chunk))
		for i, u := range chunk {
			args[i] = u
		}
		rows, err := s.UserDB.Query(
			`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE album_uid IN (`+makePlaceholders(len(chunk))+`)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r, err := scanUserAlbumRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			uaRows[r.AlbumUID] = r
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if len(uaRows) == 0 {
		return out, nil
	}

	dirSet := make(map[string]struct{}, len(uaRows))
	var dirs []string
	for _, r := range uaRows {
		if r.RelDir == "" {
			continue
		}
		for _, d := range []string{s.fullPathFromRel(r.RelDir), r.RelDir} {
			if d == "" {
				continue
			}
			if _, ok := dirSet[d]; !ok {
				dirSet[d] = struct{}{}
				dirs = append(dirs, d)
			}
		}
	}
	byDirName := make(map[string]AlbumRecord, len(uaRows))
	for start := 0; start < len(dirs); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(dirs) {
			end = len(dirs)
		}
		chunk := dirs[start:end]
		args := make([]any, len(chunk))
		for i, d := range chunk {
			args[i] = d
		}
		rows, err := s.DB.Query(`
			SELECT id, artist_id, name, artist_name, dir_path, year, genre,
			       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
			FROM albums WHERE dir_path IN (`+makePlaceholders(len(chunk))+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		batch, err := scanAlbums(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, a := range batch {
			byDirName[s.relPath(a.DirPath)+"\x00"+NormalizeMeta(a.Name)] = a
		}
	}

	unresolved := false
	for _, r := range uaRows {
		if r.RelDir != "" {
			if a, ok := byDirName[r.RelDir+"\x00"+r.NormName]; ok {
				out[r.AlbumUID] = a
				continue
			}
		}
		unresolved = true
	}
	if !unresolved {
		return out, nil
	}
	_, fullMap, err := s.resolveLibraryAlbums()
	if err != nil {
		return nil, err
	}
	for _, r := range uaRows {
		if _, ok := out[r.AlbumUID]; ok {
			continue
		}
		if a, ok := fullMap[r.AlbumUID]; ok {
			out[r.AlbumUID] = a
		}
	}
	return out, nil
}

// --- Artist Identity Registry ---

func (s *Store) loadUserArtistIndex() (map[string]*userArtistRow, error) {
	rows, err := s.UserDB.Query(`SELECT artist_uid, mbid, norm_name, name FROM user_artists`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]*userArtistRow)
	for rows.Next() {
		r := &userArtistRow{}
		if err := rows.Scan(&r.ArtistUID, &r.MBID, &r.NormName, &r.Name); err != nil {
			return nil, err
		}
		out[r.NormName] = r
	}
	return out, rows.Err()
}

func (s *Store) resolveArtistUIDWithIndex(idx map[string]*userArtistRow, a ArtistRecord, create bool) (string, error) {
	nn := NormalizeMeta(a.Name)
	if r, ok := idx[nn]; ok {
		if r.Name != a.Name {
			now := time.Now().UTC().Format(time.RFC3339)
			if _, err := s.UserDB.Exec(`UPDATE user_artists SET name = ?, updated_at = ? WHERE artist_uid = ?`, a.Name, now, r.ArtistUID); err != nil {
				slog.Warn("user_artists self-heal update failed", "artist_uid", r.ArtistUID, "name", a.Name, "err", err)
			} else {
				r.Name = a.Name
			}
		}
		return r.ArtistUID, nil
	}
	if !create {
		return "", nil
	}
	uid := newUID("r")
	now := time.Now().UTC().Format(time.RFC3339)
	r := &userArtistRow{ArtistUID: uid, NormName: nn, Name: a.Name}
	if _, err := s.UserDB.Exec(`
		INSERT INTO user_artists (artist_uid, mbid, norm_name, name, created_at, updated_at)
		VALUES (?, '', ?, ?, ?, ?)
	`, r.ArtistUID, r.NormName, r.Name, now, now); err != nil {
		return "", err
	}
	idx[nn] = r
	return uid, nil
}

func (s *Store) lookupUserArtistRow(name string) (*userArtistRow, error) {
	nn := NormalizeMeta(name)
	r := &userArtistRow{}
	err := s.UserDB.QueryRow(
		`SELECT artist_uid, mbid, norm_name, name FROM user_artists WHERE norm_name = ? LIMIT 1`, nn,
	).Scan(&r.ArtistUID, &r.MBID, &r.NormName, &r.Name)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) resolveArtistUID(a ArtistRecord, create bool) (string, error) {
	nn := NormalizeMeta(a.Name)
	r, err := s.lookupUserArtistRow(a.Name)
	if err != nil {
		return "", err
	}
	if r != nil {
		if create && r.Name != a.Name {
			now := time.Now().UTC().Format(time.RFC3339)
			if _, err := s.UserDB.Exec(`UPDATE user_artists SET name = ?, updated_at = ? WHERE artist_uid = ?`, a.Name, now, r.ArtistUID); err != nil {
				slog.Warn("user_artists self-heal update failed", "artist_uid", r.ArtistUID, "name", a.Name, "err", err)
			}
		}
		return r.ArtistUID, nil
	}
	if !create {
		return "", nil
	}
	uid := newUID("r")
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.UserDB.Exec(`
		INSERT INTO user_artists (artist_uid, mbid, norm_name, name, created_at, updated_at)
		VALUES (?, '', ?, ?, ?, ?)
	`, uid, nn, a.Name, now, now); err != nil {
		return "", err
	}
	return uid, nil
}

func (s *Store) flushUserArtistHeals(heals []*userArtistRow) {
	if len(heals) == 0 {
		return
	}
	tx, err := s.UserDB.Begin()
	if err != nil {
		slog.Warn("user_artists batch self-heal begin failed", "count", len(heals), "err", err)
		return
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`UPDATE user_artists SET name = ?, updated_at = ? WHERE artist_uid = ?`)
	if err != nil {
		slog.Warn("user_artists batch self-heal prepare failed", "count", len(heals), "err", err)
		return
	}
	defer stmt.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range heals {
		if _, err := stmt.Exec(r.Name, now, r.ArtistUID); err != nil {
			slog.Warn("user_artists batch self-heal exec failed", "artist_uid", r.ArtistUID, "err", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		slog.Warn("user_artists batch self-heal commit failed", "count", len(heals), "err", err)
	}
}

// HealUserIdentities reconciles user_tracks, user_albums, and user_artists against the current
// library.db in batch transactions. Called after scans so read endpoints never perform writes.
func (s *Store) HealUserIdentities() {
	if s.UserDB == nil || s.DB == nil {
		return
	}
	// 1. Tracks
	if idx, err := s.loadUserTrackIndex(); err == nil && len(idx.rows) > 0 {
		if songs, err := s.loadAllLibrarySongs(); err == nil {
			var heals []*userTrackRow
			seen := make(map[string]bool)
			for _, sg := range songs {
				rp := s.relPath(sg.SourcePath)
				if r := idx.matchSong(rp, sg); r != nil && !seen[r.TrackUID] {
					if s.prepareUserTrackHeal(r, rp, sg) {
						seen[r.TrackUID] = true
						heals = append(heals, r)
					}
				}
			}
			s.flushUserTrackHeals(heals)
		}
	}
	// 2. Albums
	if idx, err := s.loadUserAlbumIndex(); err == nil && len(idx.rows) > 0 {
		if albums, err := s.loadAllAlbums(); err == nil {
			var heals []*userAlbumRow
			seen := make(map[string]bool)
			for _, a := range albums {
				rd := s.relPath(a.DirPath)
				if r := idx.matchAlbum(rd, a); r != nil && !seen[r.AlbumUID] {
					if s.prepareUserAlbumHeal(r, rd, a) {
						seen[r.AlbumUID] = true
						heals = append(heals, r)
					}
				}
			}
			s.flushUserAlbumHeals(heals)
		}
	}
	// 3. Artists
	if idx, err := s.loadUserArtistIndex(); err == nil && len(idx) > 0 {
		rows, err := s.DB.Query(`SELECT name FROM artists`)
		if err == nil {
			var heals []*userArtistRow
			seen := make(map[string]bool)
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err == nil {
					if r, ok := idx[NormalizeMeta(name)]; ok && r.Name != name && !seen[r.ArtistUID] {
						r.Name = name
						seen[r.ArtistUID] = true
						heals = append(heals, r)
					}
				}
			}
			rows.Close()
			s.flushUserArtistHeals(heals)
		}
	}
}

func (s *Store) resolveLibraryArtists() (artistIDToUID map[int64]string, uidToArtist map[string]ArtistRecord, err error) {
	idx, err := s.loadUserArtistIndex()
	if err != nil {
		return nil, nil, err
	}
	if len(idx) == 0 {
		return map[int64]string{}, map[string]ArtistRecord{}, nil
	}
	rows, err := s.DB.Query(`SELECT id, name, album_count FROM artists`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	artistIDToUID = make(map[int64]string, len(idx))
	uidToArtist = make(map[string]ArtistRecord, len(idx))
	for rows.Next() {
		var a ArtistRecord
		if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount); err != nil {
			return nil, nil, err
		}
		if r, ok := idx[NormalizeMeta(a.Name)]; ok {
			artistIDToUID[a.ID] = r.ArtistUID
			if _, exists := uidToArtist[r.ArtistUID]; !exists {
				uidToArtist[r.ArtistUID] = a
			}
		}
	}
	return artistIDToUID, uidToArtist, rows.Err()
}
