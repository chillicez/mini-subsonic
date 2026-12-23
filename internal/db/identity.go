package db

import (
	"crypto/rand"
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

// ResolveOrCreateTrackUID returns the stable track_uid for a song in library.db,
// self-healing drifted signals or lazily creating a new user_tracks row when create==true.
func (s *Store) ResolveOrCreateTrackUID(sg SongRecord, create bool) (string, error) {
	idx, err := s.loadUserTrackIndex()
	if err != nil {
		return "", err
	}
	return s.resolveTrackUIDWithIndex(idx, sg, create)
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
	var heals []*userTrackRow
	seenHeal := make(map[string]bool)
	for _, sg := range songs {
		rp := s.relPath(sg.SourcePath)
		if r := idx.matchSong(rp, sg); r != nil {
			if s.prepareUserTrackHeal(r, rp, sg) && !seenHeal[r.TrackUID] {
				seenHeal[r.TrackUID] = true
				heals = append(heals, r)
			}
			songIDToUID[sg.ID] = r.TrackUID
			if _, exists := uidToSong[r.TrackUID]; !exists {
				uidToSong[r.TrackUID] = sg
			}
		}
	}
	s.flushUserTrackHeals(heals)
	return songIDToUID, uidToSong, nil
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

func (s *Store) healUserAlbumIfNeeded(r *userAlbumRow, relDir string, a AlbumRecord) {
	nn := NormalizeMeta(a.Name)
	na := NormalizeMeta(a.ArtistName)
	ch := a.CoverHash
	if ch == "" {
		ch = r.CoverHash
	}
	if r.RelDir == relDir && r.CoverHash == ch && r.NormName == nn && r.NormArtist == na &&
		r.Name == a.Name && r.ArtistName == a.ArtistName && r.Year == a.Year {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.UserDB.Exec(`
		UPDATE user_albums SET
			rel_dir = ?, cover_hash = ?, norm_name = ?, norm_artist = ?,
			name = ?, artist_name = ?, year = ?, updated_at = ?
		WHERE album_uid = ?
	`, relDir, ch, nn, na, a.Name, a.ArtistName, a.Year, now, r.AlbumUID); err != nil {
		slog.Warn("user_albums self-heal update failed", "album_uid", r.AlbumUID, "rel_dir", relDir, "err", err)
		return
	}
	r.RelDir = relDir
	r.CoverHash = ch
	r.NormName = nn
	r.NormArtist = na
	r.Name = a.Name
	r.ArtistName = a.ArtistName
	r.Year = a.Year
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
			s.healUserAlbumIfNeeded(r, rd, a)
			albumIDToUID[a.ID] = r.AlbumUID
			if _, exists := uidToAlbum[r.AlbumUID]; !exists {
				uidToAlbum[r.AlbumUID] = a
			}
		}
	}
	return albumIDToUID, uidToAlbum, nil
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
