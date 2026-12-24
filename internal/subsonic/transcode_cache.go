package subsonic

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mini-subsonic/internal/db"
)

const transcodeBuildTimeout = 120 * time.Second

type transcodeFlightCall struct {
	wg  sync.WaitGroup
	err error
}

type transcodeFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*transcodeFlightCall
}

func (g *transcodeFlightGroup) Do(key string, fn func() error) error {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*transcodeFlightCall)
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.err
	}
	c := &transcodeFlightCall{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		c.wg.Done()
	}()
	c.err = fn()
	return c.err
}

func transcodeCacheExt(outFormat string) string {
	switch outFormat {
	case "ogg":
		return "opus"
	case "adts":
		return "aac"
	default:
		return outFormat
	}
}

func (s *Server) transcodeCachePath(song *db.SongRecord, outFormat string, maxBitRate int) string {
	dir := strings.TrimSpace(s.currentCfg().TranscodeCacheDir)
	if dir == "" || song == nil {
		return ""
	}
	key := songLyricsCacheKey(song)
	if key == "" {
		key = fmt.Sprintf("song_%d", song.ID)
	}
	br := maxBitRate
	if outFormat == "flac" {
		br = 0
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s_%d.%s", key, outFormat, br, transcodeCacheExt(outFormat)))
}

// ensureTranscodedCacheFile builds (or reuses) a seekable transcoded/sliced file in TranscodeCacheDir.
// Returns (cachePath, cacheHit, err).
func (s *Server) ensureTranscodedCacheFile(
	song *db.SongRecord,
	outFormat string,
	codecArgs []string,
	maxBitRate int,
	effectiveStart, effectiveDur float64,
) (string, bool, error) {
	cachePath := s.transcodeCachePath(song, outFormat, maxBitRate)
	if cachePath == "" {
		return "", false, fmt.Errorf("transcode cache dir not configured")
	}

	if st, err := os.Stat(cachePath); err == nil && st.Size() > 0 {
		if time.Since(st.ModTime()) > time.Minute {
			now := time.Now()
			_ = os.Chtimes(cachePath, now, now)
		}
		return cachePath, true, nil
	}

	err := s.transcodeFlight.Do(cachePath, func() error {
		if st, err := os.Stat(cachePath); err == nil && st.Size() > 0 {
			return nil
		}
		dir := filepath.Dir(cachePath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		tmpF, err := os.CreateTemp(dir, ".tmp-tx-*."+transcodeCacheExt(outFormat))
		if err != nil {
			return err
		}
		tmpPath := tmpF.Name()
		_ = tmpF.Close()
		defer os.Remove(tmpPath)

		args := []string{"-v", "error", "-y"}
		if effectiveStart > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.3f", effectiveStart))
		}
		args = append(args, "-i", song.SourcePath)
		if effectiveDur > 0 {
			args = append(args, "-t", fmt.Sprintf("%.3f", effectiveDur))
		}
		args = append(args, "-map", "0:a:0", "-vn")
		args = append(args, codecArgs...)
		args = append(args, "-f", outFormat, tmpPath)

		// Decouple build from individual request cancel so rapid Range probes / seeks share one build.
		buildTimeout := transcodeBuildTimeout
		if effectiveDur > 0 {
			if scaled := time.Duration(effectiveDur)*time.Second/2 + 60*time.Second; scaled > buildTimeout {
				if scaled > 10*time.Minute {
					scaled = 10 * time.Minute
				}
				buildTimeout = scaled
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
		defer cancel()

		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		stderr := &limitedBuffer{max: 8192}
		cmd.Stderr = stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("ffmpeg cache build failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		st, err := os.Stat(tmpPath)
		if err != nil || st.Size() == 0 {
			return fmt.Errorf("ffmpeg produced empty cache file")
		}
		if err := os.Rename(tmpPath, cachePath); err != nil {
			return err
		}
		go s.pruneTranscodeCacheKeep(cachePath)
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return cachePath, false, nil
}

func (s *Server) serveCachedTranscodeFile(w http.ResponseWriter, r *http.Request, cachePath, contentType, etag string) bool {
	f, err := os.Open(cachePath)
	if err != nil {
		return false
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return false
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-transform")
	http.ServeContent(w, r, filepath.Base(cachePath), st.ModTime(), f)
	return true
}

// pruneTranscodeCache enforces TranscodeCacheMaxMB by evicting the oldest-accessed files first (LRU).
func (s *Server) pruneTranscodeCache() {
	s.pruneTranscodeCacheKeep("")
}

func (s *Server) pruneTranscodeCacheKeep(keepPath string) {
	maxMB := s.currentCfg().TranscodeCacheMaxMB
	dir := strings.TrimSpace(s.currentCfg().TranscodeCacheDir)
	if maxMB <= 0 || dir == "" {
		return
	}
	if !s.transcodePruneMu.TryLock() {
		return
	}
	defer s.transcodePruneMu.Unlock()

	maxBytes := int64(maxMB) * 1024 * 1024
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	type fileRec struct {
		path  string
		size  int64
		mtime time.Time
	}
	var files []fileRec
	var total int64
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".tmp-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileRec{
			path:  filepath.Join(dir, e.Name()),
			size:  info.Size(),
			mtime: info.ModTime(),
		})
		total += info.Size()
	}
	if total <= maxBytes {
		return
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].mtime.Before(files[j].mtime)
	})
	evicted := 0
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if keepPath != "" && f.path == keepPath {
			continue
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
			evicted++
		}
	}
	if evicted > 0 {
		slog.Info("pruned transcode cache", "evicted_files", evicted, "remaining_mb", total/(1024*1024), "max_mb", maxMB)
	}
}

const (
	cuePrefetchTailWindowSec = 8.0
	cuePrefetchDebounceDelay = 3000 * time.Millisecond
	cuePrefetchMinTailProbe  = 64 * 1024 // ignore tiny trailing ID3v1/APE tag probes at very end of file
)

type prefetchClientKey struct {
	user   string
	client string
}

type pendingPrefetch struct {
	timer  *time.Timer
	songID int64
	seq    uint64
}

type cuePrefetcher struct {
	delay   time.Duration
	sem     chan struct{}
	mu      sync.Mutex
	seq     uint64
	pending map[prefetchClientKey]*pendingPrefetch
}

func newCuePrefetcher(delay time.Duration) *cuePrefetcher {
	if delay <= 0 {
		delay = cuePrefetchDebounceDelay
	}
	return &cuePrefetcher{
		delay:   delay,
		sem:     make(chan struct{}, 1), // global capacity-1 non-blocking semaphore
		pending: make(map[prefetchClientKey]*pendingPrefetch),
	}
}

// NoteStreamActivity cancels any pending next-track prefetch for (user, client)
// as soon as the client requests ANY other song (e.g. playlist/shuffle next track or skip).
func (p *cuePrefetcher) NoteStreamActivity(user, client string, songID int64) {
	if p == nil {
		return
	}
	ck := prefetchClientKey{user: user, client: client}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cur, ok := p.pending[ck]; ok && cur.songID != songID {
		cur.timer.Stop()
		delete(p.pending, ck)
	}
}

// CancelForClient cancels any pending prefetch for (user, client) (e.g. user seeked back to start/middle).
func (p *cuePrefetcher) CancelForClient(user, client string) {
	if p == nil {
		return
	}
	ck := prefetchClientKey{user: user, client: client}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cur, ok := p.pending[ck]; ok {
		cur.timer.Stop()
		delete(p.pending, ck)
	}
}

// Schedule starts (or resets) a debounced prefetch timer for (user, client).
func (p *cuePrefetcher) Schedule(user, client string, songID int64, runFn func()) {
	if p == nil {
		return
	}
	ck := prefetchClientKey{user: user, client: client}
	p.mu.Lock()
	if cur, ok := p.pending[ck]; ok {
		cur.timer.Stop()
	}
	p.seq++
	mySeq := p.seq
	var entry *pendingPrefetch
	entry = &pendingPrefetch{
		songID: songID,
		seq:    mySeq,
		timer: time.AfterFunc(p.delay, func() {
			p.mu.Lock()
			cur, ok := p.pending[ck]
			if !ok || cur.seq != mySeq {
				p.mu.Unlock()
				return
			}
			delete(p.pending, ck)
			p.mu.Unlock()

			// Global capacity-1 non-blocking semaphore: never stack background ffmpeg processes.
			select {
			case p.sem <- struct{}{}:
				defer func() { <-p.sem }()
				runFn()
			default:
				slog.Debug("skipped next CUE prefetch: background prefetch slot busy", "user", user, "client", client, "song_id", songID)
			}
		}),
	}
	p.pending[ck] = entry
	p.mu.Unlock()
}

func parseRangeStart(r *http.Request) (int64, bool) {
	hdr := strings.TrimSpace(r.Header.Get("Range"))
	if !strings.HasPrefix(strings.ToLower(hdr), "bytes=") {
		return 0, false
	}
	spec := strings.TrimSpace(hdr[6:])
	if first, _, ok := strings.Cut(spec, ","); ok {
		spec = strings.TrimSpace(first)
	}
	startStr, _, ok := strings.Cut(spec, "-")
	if !ok || strings.TrimSpace(startStr) == "" {
		return 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	if err != nil || start <= 0 {
		return 0, false
	}
	return start, true
}

func isWithinTailWindow(rangeStart, totalBytes int64, durationSec float64) bool {
	if durationSec <= cuePrefetchTailWindowSec || totalBytes <= 0 || rangeStart <= 0 || rangeStart >= totalBytes {
		return false
	}
	// Ignore tiny trailing metadata probes (e.g. last 16KB-64KB for ID3v1/APE tags) on normal-sized files.
	if totalBytes > cuePrefetchMinTailProbe*4 && totalBytes-rangeStart < cuePrefetchMinTailProbe {
		return false
	}
	remainingSec := durationSec * (1.0 - float64(rangeStart)/float64(totalBytes))
	return remainingSec <= cuePrefetchTailWindowSec
}

func (s *Server) maybeScheduleNextCuePrefetch(r *http.Request, user, client string, song *db.SongRecord, cachePath, reqFormat string, maxBitRate int) {
	if s.cuePrefetcher == nil || song == nil || !song.IsCueTrack || song.DurationSec <= cuePrefetchTailWindowSec {
		return
	}
	if r.Method != http.MethodGet {
		return
	}
	rangeStart, ok := parseRangeStart(r)
	if !ok {
		s.cuePrefetcher.CancelForClient(user, client)
		return
	}
	st, err := os.Stat(cachePath)
	if err != nil || st.Size() <= 0 {
		return
	}
	if !isWithinTailWindow(rangeStart, st.Size(), song.DurationSec) {
		s.cuePrefetcher.CancelForClient(user, client)
		return
	}

	curSong := *song
	s.cuePrefetcher.Schedule(user, client, curSong.ID, func() {
		nextSong, err := s.store.GetNextCueSong(curSong.SourcePath, curSong.CueIndex)
		if err != nil || nextSong == nil {
			return
		}
		nextOutFormat, nextCodecArgs, _ := selectStreamProfile(nextSong, reqFormat, maxBitRate)
		nextCacheBR := maxBitRate
		if isStreamCopyArgs(nextCodecArgs) || nextOutFormat == "flac" {
			nextCacheBR = 0
		}
		nextCachePath := s.transcodeCachePath(nextSong, nextOutFormat, nextCacheBR)
		if nextCachePath == "" {
			return
		}
		if st, err := os.Stat(nextCachePath); err == nil && st.Size() > 0 {
			return
		}

		nextStart := nextSong.StartSec
		nextDur := nextSong.DurationSec
		if nextSong.EndSec.Valid && nextSong.EndSec.Float64 > nextStart {
			nextDur = nextSong.EndSec.Float64 - nextStart
		}
		if nextDur <= 0 {
			return
		}

		slog.Info("prefetching next CUE track for gapless playback",
			"user", user,
			"client", client,
			"current_song_id", curSong.ID,
			"next_song_id", nextSong.ID,
			"next_title", nextSong.Title,
			"format", nextOutFormat,
			"bitrate_kbps", nextCacheBR,
		)
		if _, _, err := s.ensureTranscodedCacheFile(nextSong, nextOutFormat, nextCodecArgs, nextCacheBR, nextStart, nextDur); err != nil {
			slog.Warn("prefetch next CUE track failed", "next_song_id", nextSong.ID, "err", err)
		}
	})
}
