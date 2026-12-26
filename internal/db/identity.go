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
	if r.CueIndex == 0 && r.MBID != "" {
		if _, exists := idx.byMBID[r.MBID]; !exists {
			idx.byMBID[r.MBID] = r
		}
	}
	if r.ContentFP != "" {
		if _, exists := idx.byFP[r.ContentFP]; !exists {
			idx.byFP[r.ContentFP] = r
		}
	}
	if r.RelPath != "" {
		pk := pathCueKey(r.RelPath, r.CueIndex)
		if _, exists := idx.byPathCue[pk]; !exists {
			idx.byPathCue[pk] = r
		}
	}
	mk := normTrackMetaKey(r.NormTitle, r.NormAlbum, r.NormArtist)
	idx.byNormMeta[mk] = append(idx.byNormMeta[mk], r)
}

func matchTrackByNormCandidates(sg SongRecord, cands []*userTrackRow) *userTrackRow {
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

func matchSongByNormCandidates(r *userTrackRow, cands []SongRecord) (SongRecord, bool) {
	if len(cands) == 0 {
		return SongRecord{}, false
	}
	var matched []SongRecord
	for _, sg := range cands {
		if sg.DurationSec > 0 && r.DurationSec > 0 {
			if math.Abs(sg.DurationSec-r.DurationSec) > 2.0 {
				continue
			}
		}
		matched = append(matched, sg)
	}
	if len(matched) == 1 {
		return matched[0], true
	}
	if len(matched) > 1 {
		var exact []SongRecord
		for _, sg := range matched {
			if sg.DiscNo == r.DiscNo && sg.TrackNo == r.TrackNo && (sg.Year == r.Year || sg.Year == 0 || r.Year == 0) {
				exact = append(exact, sg)
			}
		}
		if len(exact) == 1 {
			return exact[0], true
		}
	}
	return SongRecord{}, false
}

// matchSong runs the 4-level cascade: MBID (non-CUE) -> ContentFP -> (rel_path, cue_index) -> unique NFKC metadata + duration (±2s).
func (idx *trackIndex) matchSong(relPath string, sg SongRecord) *userTrackRow {
	if !sg.IsCueTrack && sg.MBID != "" {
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
			if sg.IsCueTrack || sg.MBID == "" || r.MBID == "" || sg.MBID == r.MBID {
				return r
			}
		}
	}
	nt := NormalizeMeta(sg.Title)
	na := NormalizeMeta(sg.Album)
	nar := NormalizeMeta(sg.Artist)
	return matchTrackByNormCandidates(sg, idx.byNormMeta[normTrackMetaKey(nt, na, nar)])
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
	if !sg.IsCueTrack && sg.MBID != "" {
		r, err := scanUserTrackRow(s.UserDB.QueryRow(
			`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE mbid = ? AND cue_index = 0 LIMIT 1`, sg.MBID,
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
			if sg.IsCueTrack || sg.MBID == "" || r.MBID == "" || sg.MBID == r.MBID {
				return r, nil
			}
		} else if err != sql.ErrNoRows {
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
	return matchTrackByNormCandidates(sg, cands), nil
}

// batchLookupUserTracks resolves a batch of SongRecords against user_tracks using 4 chunked IN
// rounds following the exact same cascade order as matchSong (MBID -> ContentFP -> rel_path -> norm).
func (s *Store) batchLookupUserTracks(songs map[int64]SongRecord) (map[int64]*userTrackRow, error) {
	out := make(map[int64]*userTrackRow, len(songs))
	if len(songs) == 0 {
		return out, nil
	}
	remaining := make([]int64, 0, len(songs))
	for id := range songs {
		remaining = append(remaining, id)
	}

	// 1. MBID (non-CUE only)
	mbidSeen := make(map[string]struct{})
	var mbids []string
	for _, id := range remaining {
		sg := songs[id]
		if !sg.IsCueTrack && sg.MBID != "" {
			if _, ok := mbidSeen[sg.MBID]; !ok {
				mbidSeen[sg.MBID] = struct{}{}
				mbids = append(mbids, sg.MBID)
			}
		}
	}
	if len(mbids) > 0 {
		byMBID := make(map[string]*userTrackRow, len(mbids))
		for start := 0; start < len(mbids); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(mbids))
			chunk := mbids[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE mbid IN (`+makePlaceholders(len(chunk))+`) AND cue_index = 0`,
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
				if r.MBID != "" {
					if _, exists := byMBID[r.MBID]; !exists {
						byMBID[r.MBID] = r
					}
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		next := remaining[:0]
		for _, id := range remaining {
			sg := songs[id]
			if !sg.IsCueTrack && sg.MBID != "" {
				if r, ok := byMBID[sg.MBID]; ok {
					out[id] = r
					continue
				}
			}
			next = append(next, id)
		}
		remaining = next
	}
	if len(remaining) == 0 {
		return out, nil
	}

	// 2. ContentFP
	fpSeen := make(map[string]struct{})
	var fps []string
	for _, id := range remaining {
		sg := songs[id]
		if sg.ContentFP != "" {
			if _, ok := fpSeen[sg.ContentFP]; !ok {
				fpSeen[sg.ContentFP] = struct{}{}
				fps = append(fps, sg.ContentFP)
			}
		}
	}
	if len(fps) > 0 {
		byFP := make(map[string]*userTrackRow, len(fps))
		for start := 0; start < len(fps); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(fps))
			chunk := fps[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE content_fp IN (`+makePlaceholders(len(chunk))+`)`,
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
				if r.ContentFP != "" {
					if _, exists := byFP[r.ContentFP]; !exists {
						byFP[r.ContentFP] = r
					}
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		next := remaining[:0]
		for _, id := range remaining {
			sg := songs[id]
			if sg.ContentFP != "" {
				if r, ok := byFP[sg.ContentFP]; ok {
					out[id] = r
					continue
				}
			}
			next = append(next, id)
		}
		remaining = next
	}
	if len(remaining) == 0 {
		return out, nil
	}

	// 3. (rel_path, cue_index)
	rpMap := make(map[int64]string, len(remaining))
	rpSeen := make(map[string]struct{})
	var rps []string
	for _, id := range remaining {
		rp := s.relPath(songs[id].SourcePath)
		rpMap[id] = rp
		if rp != "" {
			if _, ok := rpSeen[rp]; !ok {
				rpSeen[rp] = struct{}{}
				rps = append(rps, rp)
			}
		}
	}
	if len(rps) > 0 {
		byPathCue := make(map[string]*userTrackRow, len(rps))
		for start := 0; start < len(rps); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(rps))
			chunk := rps[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE rel_path IN (`+makePlaceholders(len(chunk))+`)`,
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
				if r.RelPath != "" {
					pk := pathCueKey(r.RelPath, r.CueIndex)
					if _, exists := byPathCue[pk]; !exists {
						byPathCue[pk] = r
					}
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		next := remaining[:0]
		for _, id := range remaining {
			sg := songs[id]
			rp := rpMap[id]
			if rp != "" {
				if r, ok := byPathCue[pathCueKey(rp, sg.CueIndex)]; ok {
					if sg.IsCueTrack || sg.MBID == "" || r.MBID == "" || sg.MBID == r.MBID {
						out[id] = r
						continue
					}
				}
			}
			next = append(next, id)
		}
		remaining = next
	}
	if len(remaining) == 0 {
		return out, nil
	}

	// 4. Normalized metadata fallback (hits idx_user_tracks_norm leading column norm_title).
	ntSeen := make(map[string]struct{})
	var normTitles []string
	for _, id := range remaining {
		nt := NormalizeMeta(songs[id].Title)
		if _, ok := ntSeen[nt]; !ok {
			ntSeen[nt] = struct{}{}
			normTitles = append(normTitles, nt)
		}
	}
	if len(normTitles) > 0 {
		byNorm := make(map[string][]*userTrackRow)
		for start := 0; start < len(normTitles); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(normTitles))
			chunk := normTitles[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userTrackSelectCols+` FROM user_tracks WHERE norm_title IN (`+makePlaceholders(len(chunk))+`)`,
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
				mk := normTrackMetaKey(r.NormTitle, r.NormAlbum, r.NormArtist)
				byNorm[mk] = append(byNorm[mk], r)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		for _, id := range remaining {
			sg := songs[id]
			mk := normTrackMetaKey(NormalizeMeta(sg.Title), NormalizeMeta(sg.Album), NormalizeMeta(sg.Artist))
			if r := matchTrackByNormCandidates(sg, byNorm[mk]); r != nil {
				out[id] = r
			}
		}
	}
	return out, nil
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
// using indexed lookups in the exact same 4-level cascade as matchSong:
// MBID (non-CUE) -> ContentFP -> (source_path, cue_index) -> indexed title metadata.
// Never falls back to a full-library table scan when stale/deleted UIDs are present.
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
	utRows := make([]*userTrackRow, 0, len(unique))
	for start := 0; start < len(unique); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(unique))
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
			utRows = append(utRows, r)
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

	unresolved := utRows

	// 2. Cascade level 1: MBID (non-CUE only, hits idx_songs_mbid).
	mbidSeen := make(map[string]struct{})
	var mbids []string
	for _, r := range unresolved {
		if r.CueIndex == 0 && r.MBID != "" {
			if _, ok := mbidSeen[r.MBID]; !ok {
				mbidSeen[r.MBID] = struct{}{}
				mbids = append(mbids, r.MBID)
			}
		}
	}
	if len(mbids) > 0 {
		songsByMBID := make(map[string]SongRecord, len(mbids))
		for start := 0; start < len(mbids); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(mbids))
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
				FROM songs
				WHERE mbid IN (`+makePlaceholders(len(chunk))+`) AND is_cue_track = 0
				ORDER BY id ASC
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
					if _, exists := songsByMBID[sg.MBID]; !exists {
						songsByMBID[sg.MBID] = sg
					}
				}
			}
		}
		next := unresolved[:0]
		for _, r := range unresolved {
			if r.CueIndex == 0 && r.MBID != "" {
				if sg, ok := songsByMBID[r.MBID]; ok {
					out[r.TrackUID] = sg
					continue
				}
			}
			next = append(next, r)
		}
		unresolved = next
	}
	if len(unresolved) == 0 {
		return out, nil
	}

	// 3. Cascade level 2: ContentFP (hits idx_songs_content_fp).
	fpSeen := make(map[string]struct{})
	var fps []string
	for _, r := range unresolved {
		if r.ContentFP != "" {
			if _, ok := fpSeen[r.ContentFP]; !ok {
				fpSeen[r.ContentFP] = struct{}{}
				fps = append(fps, r.ContentFP)
			}
		}
	}
	if len(fps) > 0 {
		songsByFP := make(map[string]SongRecord, len(fps))
		for start := 0; start < len(fps); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(fps))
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
				FROM songs
				WHERE content_fp IN (`+makePlaceholders(len(chunk))+`)
				ORDER BY id ASC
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
					if _, exists := songsByFP[sg.ContentFP]; !exists {
						songsByFP[sg.ContentFP] = sg
					}
				}
			}
		}
		next := unresolved[:0]
		for _, r := range unresolved {
			if r.ContentFP != "" {
				if sg, ok := songsByFP[r.ContentFP]; ok {
					out[r.TrackUID] = sg
					continue
				}
			}
			next = append(next, r)
		}
		unresolved = next
	}
	if len(unresolved) == 0 {
		return out, nil
	}

	// 4. Cascade level 3: (source_path, cue_index) (hits idx_songs_source_path).
	pathSet := make(map[string]struct{}, len(unresolved))
	var paths []string
	for _, r := range unresolved {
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
	if len(paths) > 0 {
		songsByPathCue := make(map[string]SongRecord, len(unresolved))
		for start := 0; start < len(paths); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(paths))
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
				ORDER BY id ASC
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
				pk := pathCueKey(s.relPath(sg.SourcePath), sg.CueIndex)
				if _, exists := songsByPathCue[pk]; !exists {
					songsByPathCue[pk] = sg
				}
			}
		}
		next := unresolved[:0]
		for _, r := range unresolved {
			if r.RelPath != "" {
				if sg, ok := songsByPathCue[pathCueKey(r.RelPath, r.CueIndex)]; ok {
					if sg.IsCueTrack || r.CueIndex > 0 || sg.MBID == "" || r.MBID == "" || sg.MBID == r.MBID {
						out[r.TrackUID] = sg
						continue
					}
				}
			}
			next = append(next, r)
		}
		unresolved = next
	}
	if len(unresolved) == 0 {
		return out, nil
	}

	// 5. Cascade level 4: indexed metadata fallback (hits idx_songs_title_nocase; no full-library scan).
	titleSeen := make(map[string]struct{})
	var titles []string
	for _, r := range unresolved {
		if r.Title == "" {
			continue
		}
		key := strings.ToLower(r.Title)
		if _, ok := titleSeen[key]; !ok {
			titleSeen[key] = struct{}{}
			titles = append(titles, r.Title)
		}
	}
	if len(titles) > 0 {
		byNorm := make(map[string][]SongRecord)
		for start := 0; start < len(titles); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(titles))
			chunk := titles[start:end]
			args := make([]any, len(chunk))
			for i, t := range chunk {
				args[i] = t
			}
			rows, err := s.DB.Query(`
				SELECT id, album_id, artist_id, source_path, cue_index,
				       track_no, disc_no, title, artist, album, album_artist,
				       year, genre, duration_sec, start_sec, end_sec,
				       is_cue_track, suffix, bit_rate, sample_rate, channels,
				       size_bytes, content_type, file_mtime, created_at, content_fp, mbid
				FROM songs
				WHERE title COLLATE NOCASE IN (`+makePlaceholders(len(chunk))+`)
				ORDER BY id ASC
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
				mk := normTrackMetaKey(NormalizeMeta(sg.Title), NormalizeMeta(sg.Album), NormalizeMeta(sg.Artist))
				byNorm[mk] = append(byNorm[mk], sg)
			}
		}
		for _, r := range unresolved {
			mk := normTrackMetaKey(r.NormTitle, r.NormAlbum, r.NormArtist)
			if sg, ok := matchSongByNormCandidates(r, byNorm[mk]); ok {
				out[r.TrackUID] = sg
			}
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

// batchLookupUserAlbums resolves a batch of AlbumRecords against user_albums using 3 chunked IN
// rounds following the exact same cascade order as matchAlbum:
// (rel_dir, cover_hash) -> (rel_dir, norm_name) -> unique cover_hash -> (norm_name, norm_artist).
func (s *Store) batchLookupUserAlbums(albums map[int64]AlbumRecord) (map[int64]*userAlbumRow, error) {
	out := make(map[int64]*userAlbumRow, len(albums))
	if len(albums) == 0 {
		return out, nil
	}
	remaining := make([]int64, 0, len(albums))
	for id := range albums {
		remaining = append(remaining, id)
	}

	// 1. (rel_dir, cover_hash) and (rel_dir, norm_name) via idx_user_albums_dir
	rdMap := make(map[int64]string, len(remaining))
	rdSeen := make(map[string]struct{})
	var rds []string
	for _, id := range remaining {
		rd := s.relPath(albums[id].DirPath)
		rdMap[id] = rd
		if rd != "" {
			if _, ok := rdSeen[rd]; !ok {
				rdSeen[rd] = struct{}{}
				rds = append(rds, rd)
			}
		}
	}
	if len(rds) > 0 {
		byDirCover := make(map[string]*userAlbumRow, len(rds))
		byDirName := make(map[string]*userAlbumRow, len(rds))
		for start := 0; start < len(rds); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(rds))
			chunk := rds[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE rel_dir IN (`+makePlaceholders(len(chunk))+`)`,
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
				if r.RelDir != "" && r.CoverHash != "" {
					k := r.RelDir + "\x00" + r.CoverHash
					if _, exists := byDirCover[k]; !exists {
						byDirCover[k] = r
					}
				}
				if r.RelDir != "" {
					k := r.RelDir + "\x00" + r.NormName
					if _, exists := byDirName[k]; !exists {
						byDirName[k] = r
					}
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		next := remaining[:0]
		for _, id := range remaining {
			al := albums[id]
			rd := rdMap[id]
			if rd != "" && al.CoverHash != "" {
				if r, ok := byDirCover[rd+"\x00"+al.CoverHash]; ok {
					out[id] = r
					continue
				}
			}
			if rd != "" {
				if r, ok := byDirName[rd+"\x00"+NormalizeMeta(al.Name)]; ok {
					out[id] = r
					continue
				}
			}
			next = append(next, id)
		}
		remaining = next
	}
	if len(remaining) == 0 {
		return out, nil
	}

	// 2. Unique cover_hash via idx_user_albums_cover
	chSeen := make(map[string]struct{})
	var hashes []string
	for _, id := range remaining {
		if ch := albums[id].CoverHash; ch != "" {
			if _, ok := chSeen[ch]; !ok {
				chSeen[ch] = struct{}{}
				hashes = append(hashes, ch)
			}
		}
	}
	if len(hashes) > 0 {
		byCover := make(map[string][]*userAlbumRow, len(hashes))
		for start := 0; start < len(hashes); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(hashes))
			chunk := hashes[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE cover_hash IN (`+makePlaceholders(len(chunk))+`)`,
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
				if r.CoverHash != "" {
					byCover[r.CoverHash] = append(byCover[r.CoverHash], r)
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		next := remaining[:0]
		for _, id := range remaining {
			if ch := albums[id].CoverHash; ch != "" && len(byCover[ch]) == 1 {
				out[id] = byCover[ch][0]
				continue
			}
			next = append(next, id)
		}
		remaining = next
	}
	if len(remaining) == 0 {
		return out, nil
	}

	// 3. Normalized (norm_name, norm_artist) fallback via idx_user_albums_norm
	nnSeen := make(map[string]struct{})
	var normNames []string
	for _, id := range remaining {
		nn := NormalizeMeta(albums[id].Name)
		if _, ok := nnSeen[nn]; !ok {
			nnSeen[nn] = struct{}{}
			normNames = append(normNames, nn)
		}
	}
	if len(normNames) > 0 {
		byNorm := make(map[string][]*userAlbumRow)
		for start := 0; start < len(normNames); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(normNames))
			chunk := normNames[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.UserDB.Query(
				`SELECT `+userAlbumSelectCols+` FROM user_albums WHERE norm_name IN (`+makePlaceholders(len(chunk))+`)`,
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
				mk := r.NormName + "\x00" + r.NormArtist
				byNorm[mk] = append(byNorm[mk], r)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		for _, id := range remaining {
			al := albums[id]
			cands := byNorm[NormalizeMeta(al.Name)+"\x00"+NormalizeMeta(al.ArtistName)]
			if len(cands) == 1 {
				out[id] = cands[0]
			} else if len(cands) > 1 {
				var exact []*userAlbumRow
				for _, c := range cands {
					if c.Year == al.Year {
						exact = append(exact, c)
					}
				}
				if len(exact) == 1 {
					out[id] = exact[0]
				}
			}
		}
	}
	return out, nil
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

// resolveAlbumUIDsToAlbums resolves a specific set of album_uids into current library.db AlbumRecords
// using indexed lookups ((dir_path, cover_hash) -> (dir_path, norm_name) -> unique cover_hash -> name COLLATE NOCASE).
// Never falls back to a full-library table scan when stale/deleted UIDs are present.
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
	uaRows := make([]*userAlbumRow, 0, len(unique))
	for start := 0; start < len(unique); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(unique))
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
			uaRows = append(uaRows, r)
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

	unresolved := uaRows

	// 1. dir_path lookup (hits UNIQUE(dir_path, name) index): match (rel_dir, cover_hash) then (rel_dir, norm_name).
	dirSet := make(map[string]struct{}, len(unresolved))
	var dirs []string
	for _, r := range unresolved {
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
	if len(dirs) > 0 {
		byDirCover := make(map[string]AlbumRecord, len(unresolved))
		byDirName := make(map[string]AlbumRecord, len(unresolved))
		for start := 0; start < len(dirs); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(dirs))
			chunk := dirs[start:end]
			args := make([]any, len(chunk))
			for i, d := range chunk {
				args[i] = d
			}
			rows, err := s.DB.Query(`
				SELECT id, artist_id, name, artist_name, dir_path, year, genre,
				       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
				FROM albums
				WHERE dir_path IN (`+makePlaceholders(len(chunk))+`)
				ORDER BY id ASC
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
				rd := s.relPath(a.DirPath)
				if rd != "" && a.CoverHash != "" {
					k := rd + "\x00" + a.CoverHash
					if _, exists := byDirCover[k]; !exists {
						byDirCover[k] = a
					}
				}
				if rd != "" {
					k := rd + "\x00" + NormalizeMeta(a.Name)
					if _, exists := byDirName[k]; !exists {
						byDirName[k] = a
					}
				}
			}
		}
		next := unresolved[:0]
		for _, r := range unresolved {
			if r.RelDir != "" && r.CoverHash != "" {
				if a, ok := byDirCover[r.RelDir+"\x00"+r.CoverHash]; ok {
					out[r.AlbumUID] = a
					continue
				}
			}
			if r.RelDir != "" {
				if a, ok := byDirName[r.RelDir+"\x00"+r.NormName]; ok {
					out[r.AlbumUID] = a
					continue
				}
			}
			next = append(next, r)
		}
		unresolved = next
	}
	if len(unresolved) == 0 {
		return out, nil
	}

	// 2. Unique cover_hash lookup (hits idx_albums_cover_hash).
	chSeen := make(map[string]struct{})
	var hashes []string
	for _, r := range unresolved {
		if r.CoverHash != "" {
			if _, ok := chSeen[r.CoverHash]; !ok {
				chSeen[r.CoverHash] = struct{}{}
				hashes = append(hashes, r.CoverHash)
			}
		}
	}
	if len(hashes) > 0 {
		byCover := make(map[string][]AlbumRecord, len(hashes))
		for start := 0; start < len(hashes); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(hashes))
			chunk := hashes[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.DB.Query(`
				SELECT id, artist_id, name, artist_name, dir_path, year, genre,
				       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
				FROM albums
				WHERE cover_hash IN (`+makePlaceholders(len(chunk))+`)
				ORDER BY id ASC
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
				if a.CoverHash != "" {
					byCover[a.CoverHash] = append(byCover[a.CoverHash], a)
				}
			}
		}
		next := unresolved[:0]
		for _, r := range unresolved {
			if r.CoverHash != "" && len(byCover[r.CoverHash]) == 1 {
				out[r.AlbumUID] = byCover[r.CoverHash][0]
				continue
			}
			next = append(next, r)
		}
		unresolved = next
	}
	if len(unresolved) == 0 {
		return out, nil
	}

	// 3. Indexed name metadata fallback (hits idx_albums_name_nocase; no full-library scan).
	nameSeen := make(map[string]struct{})
	var names []string
	for _, r := range unresolved {
		if r.Name == "" {
			continue
		}
		key := strings.ToLower(r.Name)
		if _, ok := nameSeen[key]; !ok {
			nameSeen[key] = struct{}{}
			names = append(names, r.Name)
		}
	}
	if len(names) > 0 {
		byNorm := make(map[string][]AlbumRecord)
		for start := 0; start < len(names); start += sqlInChunkSize {
			end := min(start+sqlInChunkSize, len(names))
			chunk := names[start:end]
			args := make([]any, len(chunk))
			for i, v := range chunk {
				args[i] = v
			}
			rows, err := s.DB.Query(`
				SELECT id, artist_id, name, artist_name, dir_path, year, genre,
				       cover_source_type, cover_source_path, cover_hash, song_count, duration_sec, created_at
				FROM albums
				WHERE name COLLATE NOCASE IN (`+makePlaceholders(len(chunk))+`)
				ORDER BY id ASC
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
				mk := NormalizeMeta(a.Name) + "\x00" + NormalizeMeta(a.ArtistName)
				byNorm[mk] = append(byNorm[mk], a)
			}
		}
		for _, r := range unresolved {
			cands := byNorm[r.NormName+"\x00"+r.NormArtist]
			if len(cands) == 1 {
				out[r.AlbumUID] = cands[0]
			} else if len(cands) > 1 {
				var exact []AlbumRecord
				for _, a := range cands {
					if a.Year == r.Year {
						exact = append(exact, a)
					}
				}
				if len(exact) == 1 {
					out[r.AlbumUID] = exact[0]
				}
			}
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

// resolveArtistUIDsToArtists resolves a specific set of artist_uids into current library.db ArtistRecords
// using indexed lookups on user_artists(artist_uid) and artists(name COLLATE NOCASE).
func (s *Store) resolveArtistUIDsToArtists(uids []string) (map[string]ArtistRecord, error) {
	out := make(map[string]ArtistRecord, len(uids))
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

	uaRows := make([]*userArtistRow, 0, len(unique))
	for start := 0; start < len(unique); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(unique))
		chunk := unique[start:end]
		args := make([]any, len(chunk))
		for i, u := range chunk {
			args[i] = u
		}
		rows, err := s.UserDB.Query(
			`SELECT artist_uid, mbid, norm_name, name FROM user_artists WHERE artist_uid IN (`+makePlaceholders(len(chunk))+`)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r := &userArtistRow{}
			if err := rows.Scan(&r.ArtistUID, &r.MBID, &r.NormName, &r.Name); err != nil {
				rows.Close()
				return nil, err
			}
			uaRows = append(uaRows, r)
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

	nameSeen := make(map[string]struct{}, len(uaRows))
	names := make([]string, 0, len(uaRows))
	for _, r := range uaRows {
		for _, cand := range []string{r.Name, r.NormName} {
			if cand == "" {
				continue
			}
			key := strings.ToLower(cand)
			if _, ok := nameSeen[key]; !ok {
				nameSeen[key] = struct{}{}
				names = append(names, cand)
			}
		}
	}
	if len(names) == 0 {
		return out, nil
	}

	byNorm := make(map[string]ArtistRecord, len(names))
	for start := 0; start < len(names); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(names))
		chunk := names[start:end]
		args := make([]any, len(chunk))
		for i, n := range chunk {
			args[i] = n
		}
		rows, err := s.DB.Query(
			`SELECT id, name, album_count FROM artists WHERE name COLLATE NOCASE IN (`+makePlaceholders(len(chunk))+`) ORDER BY id ASC`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a ArtistRecord
			if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount); err != nil {
				rows.Close()
				return nil, err
			}
			nn := NormalizeMeta(a.Name)
			if _, exists := byNorm[nn]; !exists {
				byNorm[nn] = a
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}

	for _, r := range uaRows {
		if a, ok := byNorm[r.NormName]; ok {
			out[r.ArtistUID] = a
		}
	}
	return out, nil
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
