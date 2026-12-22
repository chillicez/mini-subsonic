package subsonic

import (
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mini-subsonic/internal/db"
)

func (s *Server) handleGetCoverArt(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.FormValue("id"))
	if rawID == "" {
		s.writeResponse(w, r, errResponse(10, "Missing parameter 'id'"))
		return
	}
	size := parseIntDefault(r.FormValue("size"), 0)
	if size < 0 {
		size = 0
	}
	if size > 2048 {
		size = 2048
	}

	album, err := s.resolveCoverAlbum(rawID)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if album == nil || album.CoverSourceType == "" || album.CoverSourceType == "none" || album.CoverSourcePath == "" {
		s.writeResponse(w, r, errResponse(70, "Cover art not found"))
		return
	}

	cachePath, contentType, err := s.ensureCoverCached(r.Context(), album, size)
	if err != nil {
		slog.Error("cover art error", "album_id", album.ID, "cover_type", album.CoverSourceType, "source_path", album.CoverSourcePath, "err", err)
		s.writeResponse(w, r, errResponse(70, "Failed to load cover art"))
		return
	}

	f, err := os.Open(cachePath)
	if err != nil {
		s.writeResponse(w, r, errResponse(70, "Cover art cache unreadable"))
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		s.writeResponse(w, r, errResponse(70, "Cover art stat failed"))
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, filepath.Base(cachePath), st.ModTime(), f)
}

func (s *Server) resolveCoverAlbum(rawID string) (*db.AlbumRecord, error) {
	if strings.HasPrefix(rawID, "cv-") {
		hash := strings.TrimSpace(strings.TrimPrefix(rawID, "cv-"))
		if hash == "" {
			return nil, nil
		}
		return s.store.GetAlbumByCoverHash(hash)
	}
	id, ok := parseIDParam(rawID)
	if !ok {
		return nil, nil
	}
	if strings.HasPrefix(rawID, "tr-") || strings.HasPrefix(rawID, "sg-") {
		song, err := s.store.GetSongByID(id)
		if err != nil || song == nil {
			return nil, err
		}
		return s.store.GetAlbumByID(song.AlbumID)
	}
	album, err := s.store.GetAlbumByID(id)
	if err != nil {
		return nil, err
	}
	if album != nil {
		return album, nil
	}
	// Fallback: treat bare numeric ID as song ID if album not found.
	song, err := s.store.GetSongByID(id)
	if err != nil || song == nil {
		return nil, err
	}
	return s.store.GetAlbumByID(song.AlbumID)
}

// coverCacheKey identifies the cover source by path, mtime and size, so cache entries are
// invalidated when the source changes or when album IDs are reused after a DB rebuild.
func coverCacheKey(album *db.AlbumRecord) (string, error) {
	if album.CoverHash != "" {
		return "cv_" + album.CoverHash, nil
	}
	st, err := os.Stat(album.CoverSourcePath)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%d", album.CoverSourcePath, st.ModTime().UnixNano(), st.Size())))
	return fmt.Sprintf("al_%d_%x", album.ID, sum[:6]), nil
}

func (s *Server) ensureCoverCached(ctx context.Context, album *db.AlbumRecord, size int) (string, string, error) {
	key, err := coverCacheKey(album)
	if err != nil {
		return "", "", fmt.Errorf("cover source unavailable: %w", err)
	}
	if size == 0 && album.CoverSourceType == "external" {
		ext := strings.ToLower(filepath.Ext(album.CoverSourcePath))
		if ext == "" {
			ext = ".jpg"
		}
		cachePath := filepath.Join(s.currentCfg().CoverCacheDir, key+"_orig"+ext)
		ct := imageContentType(ext)
		if _, err := os.Stat(cachePath); err == nil {
			return cachePath, ct, nil
		}
		err := s.doCoverFlight(cachePath, func() error {
			if _, err := os.Stat(cachePath); err == nil {
				return nil
			}
			return copyFileAtomic(album.CoverSourcePath, cachePath)
		})
		if err != nil {
			return "", "", err
		}
		return cachePath, ct, nil
	}

	// Either embedded extraction or resized thumbnail -> store as JPEG in cache/covers/.
	name := key + "_orig.jpg"
	if size > 0 {
		name = fmt.Sprintf("%s_%d.jpg", key, size)
	}
	cachePath := filepath.Join(s.currentCfg().CoverCacheDir, name)
	if _, err := os.Stat(cachePath); err == nil {
		return cachePath, "image/jpeg", nil
	}

	err = s.doCoverFlight(cachePath, func() error {
		if _, err := os.Stat(cachePath); err == nil {
			return nil
		}
		tmpPath := fmt.Sprintf("%s.%d.tmp", cachePath, time.Now().UnixNano())
		defer os.Remove(tmpPath)

		args := []string{
			"-v", "error",
			"-y",
			"-i", album.CoverSourcePath,
			"-an",
			"-map", "0:v:0",
			"-frames:v", "1",
		}
		if size > 0 {
			args = append(args, "-vf", fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease", size, size))
		}
		args = append(args, "-f", "image2", "-c:v", "mjpeg", "-q:v", "2", tmpPath)

		// Use a bounded background context so one impatient caller canceling does not fail sibling waiters.
		buildCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		cmd := exec.CommandContext(buildCtx, "ffmpeg", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("ffmpeg cover extract/resize failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return os.Rename(tmpPath, cachePath)
	})
	if err != nil {
		return "", "", err
	}
	return cachePath, "image/jpeg", nil
}

func copyFileAtomic(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	tmpPath := fmt.Sprintf("%s.%d.tmp", dstPath, time.Now().UnixNano())
	dst, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

func imageContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	default:
		return "image/jpeg"
	}
}

// doCoverFlight deduplicates concurrent cache builds for the same target cachePath.
func (s *Server) doCoverFlight(cachePath string, fn func() error) error {
	s.coverMu.Lock()
	if c, ok := s.coverFlights[cachePath]; ok {
		s.coverMu.Unlock()
		<-c.done
		return c.err
	}
	c := &coverCall{done: make(chan struct{})}
	s.coverFlights[cachePath] = c
	s.coverMu.Unlock()

	defer func() {
		s.coverMu.Lock()
		delete(s.coverFlights, cachePath)
		s.coverMu.Unlock()
		close(c.done)
	}()
	c.err = fn()
	return c.err
}
