package scanner

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"mini-subsonic/internal/db"
)

// Bump scanSchemaVersion when track-building logic changes so existing libraries are re-probed once.
const (
	scanSchemaVersion   = "9"
	metaScanFingerprint = "scan_fingerprint"
	metaDirSidecarSigs  = "dir_sidecar_sigs"
	maxProbeWorkers     = 4
)

// Only these audio extensions are scanned; external .cue, .log, .m3u, .txt, .mht, etc. are strictly ignored.
var supportedAudioExts = map[string]bool{
	".mp3":  true,
	".m4a":  true,
	".aac":  true,
	".opus": true,
	".flac": true,
	".tak":  true,
	".wv":   true,
	".ape":  true,
	".tta":  true,
	".mpc":  true,
}

// Explicitly log exclusion for these external playlist / cue / metadata files.
var loggedExcludedExts = map[string]bool{
	".cue":  true,
	".m3u":  true,
	".m3u8": true,
	".log":  true,
	".txt":  true,
	".mht":  true,
}

type ScanOptions struct {
	EmbeddedCueFormats    map[string]bool
	ReadExternalCue       bool
	LossyCueMinMinutes    int
	LosslessCueMinMinutes int
	ForceFull             bool
}

type ScanSummary struct {
	Mode          string // "full" when library.db is empty, "incremental" otherwise
	ReprobeAll    bool   // incremental scan forced to re-probe everything (scan settings changed)
	ScannedFiles  int    // files actually probed via ffprobe
	SkippedFiles  int    // unchanged files skipped during incremental scan
	FailedFiles   int    // files that could not be stat'ed or probed (existing rows retained)
	UpsertedSongs int
	DeletedSongs  int64
	TotalAlbums   int
	TotalSongs    int
}

type pendingSong struct {
	rec            db.SongRecord
	hasAttachedPic bool
}

type fileStat struct {
	path  string
	mtime int64
	size  int64
}

type dirJob struct {
	dir   string
	files []fileStat
}

type dirResult struct {
	dir         string
	albumOrder  []string
	albumGroups map[string][]pendingSong
	scanned     int
	failed      []string
}

// detectTakCodecType reads the TAK STREAMINFO header.
// Returns codec type (0 = TAK 1.x legacy, 2/4 = TAK 2.x) and ok=true if valid tBaK header.
func detectTakCodecType(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return -1, false
	}
	defer f.Close()

	var hdr [16]byte
	n, err := f.Read(hdr[:])
	if err != nil || n < 9 {
		return -1, false
	}
	if string(hdr[:4]) != "tBaK" || hdr[4]&0x7f != 1 {
		return -1, false
	}
	return int(hdr[8] & 0x3f), true
}

// inspectDirSidecars reads a directory ONCE to find its preferred external cover file
// and compute a combined mtime+size signature for the cover and any .cue sidecars.
func inspectDirSidecars(dir string) (coverPath string, sig string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	coverPath, _ = findExternalCoverInEntries(dir, entries)
	var cueEntries []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".cue") {
			cueEntries = append(cueEntries, e)
		}
	}

	var sb strings.Builder
	if coverPath != "" {
		if st, err := os.Stat(coverPath); err == nil {
			fmt.Fprintf(&sb, "c:%s:%d:%d;", filepath.Base(coverPath), st.ModTime().Unix(), st.Size())
		}
	}
	sort.Slice(cueEntries, func(i, j int) bool { return cueEntries[i].Name() < cueEntries[j].Name() })
	for _, e := range cueEntries {
		if info, err := e.Info(); err == nil {
			fmt.Fprintf(&sb, "q:%s:%d:%d;", e.Name(), info.ModTime().Unix(), info.Size())
		}
	}
	return coverPath, sb.String()
}

func probeWorkers() int {
	n := runtime.NumCPU()
	if n > maxProbeWorkers {
		n = maxProbeWorkers
	}
	if n < 1 {
		n = 1
	}
	return n
}

func scanFingerprint(opts ScanOptions) string {
	formats := make([]string, 0, len(opts.EmbeddedCueFormats))
	for f := range opts.EmbeddedCueFormats {
		formats = append(formats, f)
	}
	sort.Strings(formats)
	fp := "v" + scanSchemaVersion + "|cue=" + strings.Join(formats, ",") + "|extcue=" + strconv.FormatBool(opts.ReadExternalCue) + "|lossycue=" + strconv.Itoa(opts.LossyCueMinMinutes)
	if opts.ReadExternalCue {
		fp += "|losslesscue=" + strconv.Itoa(opts.LosslessCueMinMinutes)
	}
	return fp
}

// isCompatibleScanFingerprint avoids a redundant full re-probe when upgrading from 0.10.2
// (which always stored "|losslesscue=N") to 0.10.3+ with read_external_cue=false.
func isCompatibleScanFingerprint(stored, current string, opts ScanOptions) bool {
	if stored == current {
		return true
	}
	if !opts.ReadExternalCue {
		if idx := strings.LastIndex(stored, "|losslesscue="); idx >= 0 {
			if stored[:idx] == current {
				return true
			}
		}
	}
	return false
}

// FullScan scans the media library into SQLite.
//   - Empty library.db: full scan (every file is probed).
//   - Non-empty library.db: incremental scan. A directory is re-probed as a whole when any
//     file in it was added, modified (mtime/size) or removed, or its cover.* / folder.* changed,
//     so album-level fields (album artist, cover) stay consistent. Unchanged directories are skipped.
//   - If scan settings (e.g. embedded CUE formats) changed since the last scan, everything is re-probed.
//
// ffprobe runs in a bounded worker pool outside SQLite transactions; each changed directory
// commits in its own short transaction. Per-file failures are logged and skipped without
// aborting the scan or deleting the file's existing rows.
func FullScan(store *db.Store, mediaRoot string, opts ScanOptions) (*ScanSummary, error) {
	info, err := os.Stat(mediaRoot)
	if err != nil {
		slog.Error("scan media root inaccessible", "media_root", mediaRoot, "err", err)
		return nil, fmt.Errorf("stat media root %q: %w", mediaRoot, err)
	}
	if !info.IsDir() {
		slog.Error("scan media root is not a directory", "media_root", mediaRoot)
		return nil, fmt.Errorf("media root %q is not a directory", mediaRoot)
	}

	existing, err := store.LoadExistingFiles()
	if err != nil {
		return nil, fmt.Errorf("load existing files: %w", err)
	}
	storedCovers, err := store.LoadExternalCovers()
	if err != nil {
		return nil, fmt.Errorf("load album covers: %w", err)
	}
	fingerprint := scanFingerprint(opts)
	storedFingerprint, err := store.GetMeta(metaScanFingerprint)
	if err != nil {
		return nil, fmt.Errorf("load scan fingerprint: %w", err)
	}

	summary := &ScanSummary{Mode: "full"}
	reprobeAll := true
	if len(existing) > 0 {
		summary.Mode = "incremental"
		reprobeAll = opts.ForceFull || !isCompatibleScanFingerprint(storedFingerprint, fingerprint, opts)
		summary.ReprobeAll = reprobeAll
	}

	slog.Info("scan started",
		"mode", summary.Mode,
		"reprobe_all", summary.ReprobeAll,
		"media_root", mediaRoot,
		"existing_files", len(existing),
		"workers", probeWorkers(),
	)
	if summary.ReprobeAll {
		slog.Info("scan settings changed since last scan, re-probing all files",
			"previous", storedFingerprint, "current", fingerprint)
	}

	// 1. Walk the library. Unreadable subdirectories are skipped (not fatal) and their
	//    existing rows are retained so a transient permission/IO error cannot wipe them.
	dirFiles := make(map[string][]string)
	var walkErrDirs []string
	walkErrFiles := make(map[string]bool)
	totalAudio := 0
	err = filepath.WalkDir(mediaRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == mediaRoot {
				return walkErr
			}
			slog.Error("scan walk error (skipped, existing entries retained)", "path", path, "err", walkErr)
			if d != nil && d.IsDir() {
				walkErrDirs = append(walkErrDirs, path+string(os.PathSeparator))
				return fs.SkipDir
			}
			walkErrFiles[path] = true
			return nil
		}
		if d.IsDir() {
			if fi, statErr := os.Stat(filepath.Join(path, ".nomedia")); statErr == nil && !fi.IsDir() {
				slog.Info("scan excluded directory due to .nomedia", "path", path)
				return fs.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !supportedAudioExts[ext] {
			if loggedExcludedExts[ext] {
				slog.Info("scan excluded external file", "path", path, "ext", ext)
			}
			return nil
		}
		dir := filepath.Dir(path)
		dirFiles[dir] = append(dirFiles[dir], path)
		totalAudio++
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk media root: %w", err)
	}

	// Safety guard: an empty media root (e.g. NAS share not mounted) must not prune a populated library.
	if totalAudio == 0 && len(existing) > 0 {
		slog.Error("scan found no audio files but library is not empty; aborting to avoid wiping the library (is the media share mounted?)",
			"media_root", mediaRoot, "existing_files", len(existing))
		return nil, fmt.Errorf("no audio files found under %q while %d files are indexed; refusing to prune", mediaRoot, len(existing))
	}

	seen := make(map[int64]struct{})
	keep := func(path string) {
		if e, ok := existing[path]; ok {
			for _, id := range e.SongIDs {
				seen[id] = struct{}{}
			}
		}
	}

	existingByDir := make(map[string][]string)
	for p := range existing {
		d := filepath.Dir(p)
		existingByDir[d] = append(existingByDir[d], p)
	}

	dirs := make([]string, 0, len(dirFiles))
	for d := range dirFiles {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	// Load previous per-directory external cover + .cue signatures so same-name replacements trigger rescan.
	prevSigs := make(map[string]string)
	if rawSigs, err := store.GetMeta(metaDirSidecarSigs); err == nil && rawSigs != "" {
		_ = json.Unmarshal([]byte(rawSigs), &prevSigs)
	}
	nextSigs := make(map[string]string, len(dirs))

	// 2. Classify directories: unchanged ones keep their rows, changed ones become probe jobs.
	// Use a single os.ReadDir per directory to find both external cover and .cue sidecar signatures.
	sigsChanged := false
	var jobs []dirJob
	for _, dir := range dirs {
		paths := dirFiles[dir]
		sort.Strings(paths)

		present := make(map[string]bool, len(paths))
		stats := make([]fileStat, 0, len(paths))
		dirty := reprobeAll
		for _, p := range paths {
			present[p] = true
			st, err := os.Stat(p)
			if err != nil {
				slog.Error("scan stat audio file failed (skipped, existing entries retained)", "path", p, "err", err)
				summary.FailedFiles++
				keep(p)
				continue
			}
			fst := fileStat{path: p, mtime: st.ModTime().Unix(), size: st.Size()}
			stats = append(stats, fst)
			if prev, ok := existing[p]; !ok || prev.FileMtime != fst.mtime || prev.SizeBytes != fst.size {
				dirty = true
			}
		}
		if !dirty {
			for _, p := range existingByDir[dir] {
				if !present[p] {
					dirty = true
					break
				}
			}
		}
		cover, sig := inspectDirSidecars(dir)
		nextSigs[dir] = sig
		if prevSig, ok := prevSigs[dir]; !ok || prevSig != sig {
			sigsChanged = true
		}
		if !dirty {
			if cover != storedCovers[dir] {
				dirty = true
			} else if prevSig, ok := prevSigs[dir]; ok && prevSig != sig {
				dirty = true
			}
		}
		if !dirty {
			for _, f := range stats {
				keep(f.path)
			}
			summary.SkippedFiles += len(stats)
			continue
		}
		if len(stats) > 0 {
			jobs = append(jobs, dirJob{dir: dir, files: stats})
		}
	}

	// 3. Probe changed directories concurrently; write each directory's result serially.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	workers := probeWorkers()
	jobCh := make(chan dirJob)
	resCh := make(chan dirResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobCh {
				res := probeDir(ctx, job, opts)
				select {
				case resCh <- res:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(jobCh)
		for _, job := range jobs {
			select {
			case jobCh <- job:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(resCh)
	}()

	var writeErr error
	for res := range resCh {
		if writeErr != nil {
			continue // drain until workers exit
		}
		summary.ScannedFiles += res.scanned
		summary.FailedFiles += len(res.failed)
		for _, p := range res.failed {
			keep(p)
		}
		n, err := writeDirResult(store, res, seen)
		if err != nil {
			writeErr = err
			cancel()
			continue
		}
		summary.UpsertedSongs += n
	}
	if writeErr != nil {
		return nil, writeErr
	}

	// 4. Retain rows under paths the walk could not read, then prune and recompute.
	for _, prefix := range walkErrDirs {
		for p := range existing {
			if strings.HasPrefix(p, prefix) {
				keep(p)
			}
		}
	}
	for p := range walkErrFiles {
		keep(p)
	}

	totalExistingSongs := 0
	for _, e := range existing {
		totalExistingSongs += len(e.SongIDs)
	}
	needsPrune := len(jobs) > 0 || len(seen) != totalExistingSongs || storedFingerprint != fingerprint
	if needsPrune {
		pruneTx, err := store.DB.Begin()
		if err != nil {
			return nil, fmt.Errorf("begin prune tx: %w", err)
		}
		defer pruneTx.Rollback()
		deleted, err := db.PruneAndRecompute(pruneTx, seen)
		if err != nil {
			return nil, fmt.Errorf("prune and recompute: %w", err)
		}
		if b, err := json.Marshal(nextSigs); err != nil {
			slog.Warn("marshal dir sidecar sigs failed", "err", err)
		} else if err := db.SetMeta(pruneTx, metaDirSidecarSigs, string(b)); err != nil {
			slog.Warn("save dir sidecar sigs failed", "err", err)
		}
		if err := db.SetMeta(pruneTx, metaScanFingerprint, fingerprint); err != nil {
			return nil, fmt.Errorf("save scan fingerprint: %w", err)
		}
		if err := pruneTx.Commit(); err != nil {
			return nil, fmt.Errorf("commit prune tx: %w", err)
		}
		summary.DeletedSongs = deleted
		store.HealUserIdentities()
	} else if sigsChanged || len(prevSigs) != len(nextSigs) {
		// Persist sidecar signature baseline even on clean incremental scans so future
		// in-place cover.jpg or external .cue replacements are detected reliably.
		sigTx, err := store.DB.Begin()
		if err != nil {
			slog.Warn("begin sidecar sig baseline tx failed", "err", err)
		} else {
			if b, mErr := json.Marshal(nextSigs); mErr != nil {
				slog.Warn("marshal sidecar sig baseline failed", "err", mErr)
				_ = sigTx.Rollback()
			} else if sErr := db.SetMeta(sigTx, metaDirSidecarSigs, string(b)); sErr != nil {
				slog.Warn("save sidecar sig baseline failed", "err", sErr)
				_ = sigTx.Rollback()
			} else if cErr := sigTx.Commit(); cErr != nil {
				slog.Warn("commit sidecar sig baseline failed", "err", cErr)
			}
		}
	}

	albums, err := store.ListAlbums()
	if err != nil {
		return nil, err
	}
	totalSongs, err := store.TotalSongCount()
	if err != nil {
		return nil, err
	}
	summary.TotalAlbums = len(albums)
	summary.TotalSongs = totalSongs

	slog.Info("scan completed",
		"mode", summary.Mode,
		"reprobe_all", summary.ReprobeAll,
		"media_root", mediaRoot,
		"scanned_files", summary.ScannedFiles,
		"skipped_files", summary.SkippedFiles,
		"failed_files", summary.FailedFiles,
		"albums", summary.TotalAlbums,
		"total_songs", summary.TotalSongs,
		"pruned_songs", summary.DeletedSongs,
	)
	return summary, nil
}

func probeDir(ctx context.Context, job dirJob, opts ScanOptions) dirResult {
	res := dirResult{dir: job.dir, albumGroups: make(map[string][]pendingSong)}
	for _, f := range job.files {
		if ctx.Err() != nil {
			return res
		}
		if strings.EqualFold(filepath.Ext(f.path), ".tak") {
			if codec, ok := detectTakCodecType(f.path); ok && codec == 0 {
				slog.Warn("scan skipped TAK 1.x legacy file (unsupported by FFmpeg decoder)", "path", f.path, "tak_codec_type", codec)
				continue
			}
		}

		probe, err := ProbeFile(ctx, f.path)
		if err != nil {
			slog.Error("scan ffprobe failed (skipped, existing entries retained)", "path", f.path, "err", err)
			res.failed = append(res.failed, f.path)
			continue
		}
		res.scanned++

		songs := buildPendingSongs(f.path, f.mtime, f.size, probe, opts)
		if len(songs) == 0 {
			continue
		}
		slog.Info("scan indexed audio file",
			"path", f.path,
			"suffix", probe.Suffix,
			"album", songs[0].rec.Album,
			"tracks", len(songs),
			"is_cue", songs[0].rec.IsCueTrack,
		)
		for _, ps := range songs {
			if _, exists := res.albumGroups[ps.rec.Album]; !exists {
				res.albumOrder = append(res.albumOrder, ps.rec.Album)
			}
			res.albumGroups[ps.rec.Album] = append(res.albumGroups[ps.rec.Album], ps)
		}
	}
	return res
}

func writeDirResult(store *db.Store, res dirResult, seen map[int64]struct{}) (int, error) {
	if len(res.albumOrder) == 0 {
		return 0, nil
	}
	extCoverPath, hasExtCover := FindExternalCover(res.dir)

	tx, err := store.DB.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin dir tx: %w", err)
	}
	defer tx.Rollback()

	upserted := 0
	for _, albName := range res.albumOrder {
		group := res.albumGroups[albName]
		if len(group) == 0 {
			continue
		}

		coverType, coverPath := "none", ""
		if hasExtCover {
			coverType, coverPath = "external", extCoverPath
		} else {
			for _, ps := range group {
				if ps.hasAttachedPic {
					coverType, coverPath = "embedded", ps.rec.SourcePath
					break
				}
			}
		}

		albArtist := pickAlbumArtist(group)
		albArtistID, err := db.UpsertArtist(tx, albArtist)
		if err != nil {
			return 0, err
		}
		albumID, err := db.UpsertAlbum(tx, db.AlbumRecord{
			ArtistID:        albArtistID,
			Name:            albName,
			ArtistName:      albArtist,
			DirPath:         res.dir,
			Year:            pickAlbumYear(group),
			Genre:           pickAlbumGenre(group),
			CoverSourceType: coverType,
			CoverSourcePath: coverPath,
			CoverHash:       ComputeCoverHash(coverPath),
		})
		if err != nil {
			return 0, err
		}

		for _, ps := range group {
			songArtistID, err := db.UpsertArtist(tx, ps.rec.Artist)
			if err != nil {
				return 0, err
			}
			ps.rec.AlbumID = albumID
			ps.rec.ArtistID = songArtistID
			songID, err := db.UpsertSong(tx, ps.rec)
			if err != nil {
				return 0, err
			}
			seen[songID] = struct{}{}
			upserted++
		}

		// Refresh aggregates immediately so albums and artists are browsable while a large scan runs.
		if _, err := tx.Exec(`
			UPDATE albums SET
				song_count = (SELECT COUNT(*) FROM songs WHERE album_id = ?),
				duration_sec = COALESCE((SELECT SUM(duration_sec) FROM songs WHERE album_id = ?), 0)
			WHERE id = ?
		`, albumID, albumID, albumID); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`
			UPDATE artists SET
				album_count = (SELECT COUNT(*) FROM albums WHERE artist_id = ?)
			WHERE id = ?
		`, albArtistID, albArtistID); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit dir tx: %w", err)
	}
	return upserted, nil
}

func cueSheetToPendingSongs(
	base db.SongRecord,
	sheet *CueSheet,
	p *ProbeResult,
	dirName, rawContainerAlbum, rawContainerArtist, containerAlbumArtist string,
	containerYear int,
	containerGenre string,
	containerDisc int,
	preferContainerTags bool,
) []pendingSong {
	var (
		albTitle  string
		albArtist string
		year      int
		genre     string
		discNo    int
	)
	if preferContainerTags {
		// Embedded CUE in lossless container: container tags take priority over CUE sheet metadata.
		albTitle = firstNonEmpty(rawContainerAlbum, sheet.Title, dirName)
		albArtist = firstNonEmpty(containerAlbumArtist, rawContainerArtist, sheet.Performer, "Unknown Artist")
		year = containerYear
		if year == 0 {
			year = sheet.Year
		}
		genre = firstNonEmpty(containerGenre, sheet.Genre)
		discNo = containerDisc
		if discNo == 0 {
			discNo = sheet.DiscNo
		}
	} else {
		// External CUE (untagged lossless / long lossy mix): CUE sheet metadata takes priority.
		albTitle = firstNonEmpty(sheet.Title, rawContainerAlbum, dirName)
		albArtist = firstNonEmpty(sheet.Performer, containerAlbumArtist, rawContainerArtist, "Unknown Artist")
		year = sheet.Year
		if year == 0 {
			year = containerYear
		}
		genre = firstNonEmpty(sheet.Genre, containerGenre)
		discNo = sheet.DiscNo
		if discNo == 0 {
			discNo = containerDisc
		}
	}
	if discNo <= 0 {
		discNo = 1
	}

	out := make([]pendingSong, 0, len(sheet.Tracks))
	for _, tr := range sheet.Tracks {
		rec := base
		// CUE tracks must not inherit the whole-disc container's track MBID;
		// otherwise all split tracks would collide onto one user_tracks identity.
		rec.MBID = ""
		rec.CueIndex = tr.TrackNo
		rec.TrackNo = tr.TrackNo
		rec.DiscNo = discNo
		if preferContainerTags {
			trackTagTitle := p.Tag(fmt.Sprintf("cue_track%02d_title", tr.TrackNo))
			trackTagArtist := p.Tag(
				fmt.Sprintf("cue_track%02d_artist", tr.TrackNo),
				fmt.Sprintf("cue_track%02d_performer", tr.TrackNo),
			)
			rec.Title = firstNonEmpty(trackTagTitle, tr.Title)
			rec.Artist = firstNonEmpty(trackTagArtist, tr.Performer, albArtist)
		} else {
			rec.Title = tr.Title
			rec.Artist = firstNonEmpty(tr.Performer, albArtist)
		}
		rec.Album = albTitle
		rec.AlbumArtist = albArtist
		rec.Year = year
		rec.Genre = genre
		rec.DurationSec = tr.DurationSec
		rec.StartSec = tr.StartSec
		rec.EndSec = sql.NullFloat64{Float64: tr.EndSec, Valid: true}
		rec.IsCueTrack = true
		rec.ContentFP = ComputeTrackFingerprint(base.ContentFP, true, tr.TrackNo, tr.StartSec, tr.DurationSec)
		out = append(out, pendingSong{rec: rec, hasAttachedPic: p.HasAttachedPic})
	}
	return out
}

func buildPendingSongs(fpath string, mtime, fileSize int64, p *ProbeResult, opts ScanOptions) []pendingSong {
	dirName := filepath.Base(filepath.Dir(fpath))
	rawContainerAlbum := p.Tag("album")
	containerAlbum := firstNonEmpty(rawContainerAlbum, dirName)
	rawContainerArtist := p.Tag("artist", "performer")
	containerArtist := firstNonEmpty(rawContainerArtist, "Unknown Artist")
	containerAlbumArtist := p.Tag("album_artist", "albumartist", "album artist")
	containerYear := parseYear(p.Tag("date", "year", "tyer", "tdrc"))
	containerGenre := p.Tag("genre")
	containerDisc := parseSlashInt(p.Tag("disc", "discnumber"), 0)

	fileFP := ComputeFileFingerprint(fpath)
	trackMBID := p.Tag("musicbrainz_trackid", "musicbrainz_recordingid", "musicbrainz recording id")
	base := db.SongRecord{
		SourcePath:  fpath,
		DiscNo:      1,
		Suffix:      p.Suffix,
		BitRate:     p.BitRateKbps,
		SampleRate:  p.SampleRate,
		Channels:    p.Channels,
		SizeBytes:   fileSize,
		ContentType: p.ContentType,
		FileMtime:   mtime,
		ContentFP:   fileFP,
		MBID:        trackMBID,
	}

	// 1. Embedded CUE (only for configured lossless formats). If valid, ignore any external .cue.
	//    Container tags take priority over embedded CUE metadata.
	if opts.EmbeddedCueFormats[p.Suffix] {
		if cueRaw := p.Tag("cuesheet"); cueRaw != "" {
			sheet, err := ParseEmbeddedCue(cueRaw, p.DurationSec)
			if err != nil {
				slog.Error("embedded CUE parse error", "path", fpath, "err", err)
			} else {
				return cueSheetToPendingSongs(base, sheet, p, dirName, rawContainerAlbum, rawContainerArtist, containerAlbumArtist, containerYear, containerGenre, containerDisc, true)
			}
		}
	}

	// 2. Untagged lossless file without embedded CUE:
	//    Optionally look up external .cue (<filename>.cue -> <stem>.cue, target <filename> -> <stem>.wav).
	if isLosslessProbe(p) && !hasCoreTags(p) {
		if opts.ReadExternalCue {
			if cueFile, sheet, ok := findMatchingExternalCue(fpath, p.DurationSec, true); ok {
				slog.Info("scan matched external CUE for untagged lossless file",
					"path", fpath,
					"cue_path", cueFile,
					"tracks", len(sheet.Tracks),
				)
				return cueSheetToPendingSongs(base, sheet, p, dirName, rawContainerAlbum, rawContainerArtist, containerAlbumArtist, containerYear, containerGenre, containerDisc, false)
			}
		}
		slog.Warn("scan skipped untagged lossless file without embedded or matching external CUE",
			"path", fpath,
			"suffix", p.Suffix,
			"codec", p.AudioCodec,
			"read_external_cue", opts.ReadExternalCue,
		)
		return nil
	}
	// 2.5 Tagged lossless file >= LosslessCueMinMinutes (e.g. whole-disc image with junk title tag):
	//     allow matching external multi-track .cue (<filename>.cue -> <stem>.cue, target <filename> -> <stem>.wav).
	if isLosslessProbe(p) && opts.ReadExternalCue && opts.LosslessCueMinMinutes > 0 && p.DurationSec >= float64(opts.LosslessCueMinMinutes)*60 {
		if cueFile, sheet, ok := findMatchingExternalCue(fpath, p.DurationSec, true); ok && len(sheet.Tracks) > 1 {
			slog.Info("scan matched external CUE for long lossless file",
				"path", fpath,
				"cue_path", cueFile,
				"tracks", len(sheet.Tracks),
				"duration_sec", p.DurationSec,
			)
			return cueSheetToPendingSongs(base, sheet, p, dirName, rawContainerAlbum, rawContainerArtist, containerAlbumArtist, containerYear, containerGenre, containerDisc, false)
		}
	}
	// 3. Long lossy mix (> X minutes): automatically look for a matching single-FILE multi-track CUE.
	if !isLosslessProbe(p) && opts.LossyCueMinMinutes > 0 && p.DurationSec > float64(opts.LossyCueMinMinutes)*60 {
		if cueFile, sheet, ok := findMatchingExternalCue(fpath, p.DurationSec, false); ok && len(sheet.Tracks) > 1 {
			slog.Info("scan matched external CUE for long lossy mix",
				"path", fpath,
				"cue_path", cueFile,
				"duration_sec", int(p.DurationSec),
				"tracks", len(sheet.Tracks),
			)
			return cueSheetToPendingSongs(base, sheet, p, dirName, rawContainerAlbum, rawContainerArtist, containerAlbumArtist, containerYear, containerGenre, containerDisc, false)
		}
	}

	// Skip lossy files that have no title tag.
	if !isLosslessProbe(p) && p.Tag("title") == "" {
		slog.Warn("scan skipped lossy file without title tag", "path", fpath, "suffix", p.Suffix, "codec", p.AudioCodec)
		return nil
	}

	rec := base
	rec.TrackNo = parseSlashInt(p.Tag("track", "tracknumber"), 0)
	rec.DiscNo = parseSlashInt(p.Tag("disc", "discnumber"), 1)
	rec.Title = firstNonEmpty(p.Tag("title"), strings.TrimSuffix(filepath.Base(fpath), filepath.Ext(fpath)))
	rec.Artist = containerArtist
	rec.Album = containerAlbum
	rec.AlbumArtist = containerAlbumArtist
	rec.Year = containerYear
	rec.Genre = containerGenre
	rec.DurationSec = p.DurationSec
	rec.EndSec = sql.NullFloat64{Float64: p.DurationSec, Valid: p.DurationSec > 0}
	return []pendingSong{{rec: rec, hasAttachedPic: p.HasAttachedPic}}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func pickAlbumArtist(group []pendingSong) string {
	for _, ps := range group {
		if a := strings.TrimSpace(ps.rec.AlbumArtist); a != "" {
			return a
		}
	}
	first := strings.TrimSpace(group[0].rec.Artist)
	if first == "" {
		return "Various Artists"
	}
	for _, ps := range group[1:] {
		if strings.TrimSpace(ps.rec.Artist) != first {
			return "Various Artists"
		}
	}
	return first
}

func pickAlbumYear(group []pendingSong) int {
	for _, ps := range group {
		if ps.rec.Year > 0 {
			return ps.rec.Year
		}
	}
	return 0
}

func pickAlbumGenre(group []pendingSong) string {
	for _, ps := range group {
		if g := strings.TrimSpace(ps.rec.Genre); g != "" {
			return g
		}
	}
	return ""
}

func isLosslessProbe(p *ProbeResult) bool {
	switch strings.ToLower(p.Suffix) {
	case "flac", "tak", "wv", "ape", "tta", "wav", "alac":
		return true
	}
	switch strings.ToLower(p.AudioCodec) {
	case "flac", "tak", "wavpack", "ape", "tta", "alac":
		return true
	}
	return strings.HasPrefix(strings.ToLower(p.AudioCodec), "pcm_")
}

func hasCoreTags(p *ProbeResult) bool {
	return p.Tag("title", "artist", "performer", "album", "album_artist", "albumartist", "album artist") != ""
}
