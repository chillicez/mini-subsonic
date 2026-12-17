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

	c.err = fn()
	c.wg.Done()

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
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
	dir := strings.TrimSpace(s.cfg.TranscodeCacheDir)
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
		ctx, cancel := context.WithTimeout(context.Background(), transcodeBuildTimeout)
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
		go s.pruneTranscodeCache()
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
	maxMB := s.cfg.TranscodeCacheMaxMB
	dir := strings.TrimSpace(s.cfg.TranscodeCacheDir)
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
		if err := os.Remove(f.path); err == nil {
			total -= f.size
			evicted++
		}
	}
	if evicted > 0 {
		slog.Info("pruned transcode cache", "evicted_files", evicted, "remaining_mb", total/(1024*1024), "max_mb", maxMB)
	}
}
