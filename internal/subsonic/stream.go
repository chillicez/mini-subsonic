package subsonic

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"mini-subsonic/internal/db"
)

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	user := r.FormValue("u")
	client := r.FormValue("c")

	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		slog.Warn("playback invalid song id", "user", user, "client", client, "raw_id", r.FormValue("id"))
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	song, err := s.store.GetSongByID(id)
	if err != nil {
		slog.Error("playback db lookup failed", "user", user, "song_id", id, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if song == nil {
		slog.Warn("playback song not found", "user", user, "client", client, "song_id", id)
		s.writeResponse(w, r, errResponse(70, "Song not found"))
		return
	}

	reqFormat := strings.ToLower(strings.TrimSpace(r.FormValue("format")))
	maxBitRate := parseIntDefault(r.FormValue("maxBitRate"), 0)
	timeOffset := parseFloatDefault(r.FormValue("timeOffset"), 0)
	if timeOffset < 0 {
		timeOffset = 0
	}

	whitelisted := s.isWhitelisted(r)
	if !whitelisted {
		policyHit := s.shouldTranscodeSong(*song)
		if reqFormat == "" && maxBitRate == 0 {
			if policyHit {
				reqFormat = s.cfg.TranscodeFormat
				maxBitRate = s.cfg.TranscodeBitRate
			} else if song.IsCueTrack && !isLosslessSong(*song) {
				// Lossy CUE mix under lossless-only mode: slice as MP3 preserving source bitrate.
				reqFormat = "mp3"
				maxBitRate = song.BitRate
			}
		}
	} else if (song.IsCueTrack || strings.EqualFold(song.Suffix, "tak")) && reqFormat == "" && maxBitRate == 0 {
		if isLosslessSong(*song) {
			reqFormat = "flac"
		} else {
			reqFormat = "mp3"
			maxBitRate = song.BitRate
		}
	}

	needsSliceOrTranscode := song.IsCueTrack ||
		strings.EqualFold(song.Suffix, "tak") ||
		timeOffset > 0 ||
		(reqFormat != "" && reqFormat != "raw") ||
		(maxBitRate > 0 && (song.BitRate == 0 || maxBitRate < song.BitRate))

	if !needsSliceOrTranscode {
		slog.Info("user playback",
			"user", user,
			"client", client,
			"remote_addr", r.RemoteAddr,
			"song_id", song.ID,
			"title", song.Title,
			"artist", song.Artist,
			"album", song.Album,
			"mode", "direct",
			"whitelisted", whitelisted,
			"format", song.Suffix,
		)
		s.serveDirectFile(w, r, song, user)
		return
	}

	s.streamWithFFmpeg(w, r, song, user, client, whitelisted, reqFormat, maxBitRate, timeOffset)
}

func (s *Server) serveDirectFile(w http.ResponseWriter, r *http.Request, song *db.SongRecord, user string) {
	f, err := os.Open(song.SourcePath)
	if err != nil {
		slog.Error("playback open media file failed", "user", user, "song_id", song.ID, "source_path", song.SourcePath, "err", err)
		s.writeResponse(w, r, errResponse(70, "Media file not found"))
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		slog.Error("playback stat media file failed", "user", user, "song_id", song.ID, "source_path", song.SourcePath, "err", err)
		s.writeResponse(w, r, errResponse(70, "Media file stat failed"))
		return
	}

	w.Header().Set("Content-Type", song.ContentType)
	http.ServeContent(w, r, filepath.Base(song.SourcePath), st.ModTime(), f)
}

func (s *Server) streamWithFFmpeg(w http.ResponseWriter, r *http.Request, song *db.SongRecord, user, client string, whitelisted bool, reqFormat string, maxBitRate int, timeOffset float64) {
	if _, err := os.Stat(song.SourcePath); err != nil {
		slog.Error("playback source file unreadable",
			"user", user,
			"song_id", song.ID,
			"title", song.Title,
			"is_cue", song.IsCueTrack,
			"source_path", song.SourcePath,
			"err", err,
		)
		s.writeResponse(w, r, errResponse(70, "Media file not found"))
		return
	}

	effectiveStart := song.StartSec + timeOffset
	var effectiveDur float64
	if song.IsCueTrack {
		if song.EndSec.Valid && song.EndSec.Float64 > effectiveStart {
			effectiveDur = song.EndSec.Float64 - effectiveStart
		} else {
			effectiveDur = song.DurationSec - timeOffset
		}
		if effectiveDur <= 0 {
			slog.Error("playback invalid CUE track range",
				"user", user,
				"song_id", song.ID,
				"title", song.Title,
				"source_path", song.SourcePath,
				"start_sec", effectiveStart,
				"duration_sec", effectiveDur,
			)
			s.writeResponse(w, r, errResponse(0, "Invalid CUE track range"))
			return
		}
	} else if song.DurationSec > 0 && timeOffset >= song.DurationSec {
		slog.Warn("playback timeOffset exceeds duration", "user", user, "song_id", song.ID, "time_offset", timeOffset, "duration_sec", song.DurationSec)
		s.writeResponse(w, r, errResponse(0, "timeOffset exceeds track duration"))
		return
	}

	outFormat, codecArgs, contentType := selectTranscodeProfile(reqFormat, maxBitRate)

	// HEAD requests only probe headers; do not spawn ffmpeg.
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Accept-Ranges", "none")
		w.WriteHeader(http.StatusOK)
		return
	}

	slog.Info("user playback",
		"user", user,
		"client", client,
		"remote_addr", r.RemoteAddr,
		"song_id", song.ID,
		"title", song.Title,
		"artist", song.Artist,
		"album", song.Album,
		"mode", "transcode",
		"whitelisted", whitelisted,
		"format", outFormat,
		"bitrate_kbps", maxBitRate,
		"is_cue", song.IsCueTrack,
		"start_sec", effectiveStart,
		"duration_sec", effectiveDur,
	)

	args := []string{"-v", "error"}
	if effectiveStart > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", effectiveStart))
	}
	args = append(args, "-i", song.SourcePath)
	if effectiveDur > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", effectiveDur))
	}
	args = append(args, "-map", "0:a:0", "-vn")
	args = append(args, codecArgs...)
	args = append(args, "-f", outFormat, "pipe:1")

	// Pass r.Context() so client disconnect or track skip immediately terminates ffmpeg.
	cmd := exec.CommandContext(r.Context(), "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		slog.Error("transcode open ffmpeg pipe failed", "user", user, "song_id", song.ID, "err", err)
		s.writeResponse(w, r, errResponse(0, "Failed to open ffmpeg pipe"))
		return
	}
	stderr := &limitedBuffer{max: 8192}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		slog.Error("transcode start ffmpeg failed", "user", user, "song_id", song.ID, "source_path", song.SourcePath, "err", err)
		s.writeResponse(w, r, errResponse(0, "Failed to start ffmpeg: "+err.Error()))
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Accept-Ranges", "none")

	_, copyErr := io.Copy(w, stdout)
	waitErr := cmd.Wait()

	if r.Context().Err() != nil {
		slog.Info("user playback canceled", "user", user, "song_id", song.ID, "title", song.Title)
		return
	}
	if copyErr != nil || waitErr != nil {
		slog.Error("transcode error",
			"user", user,
			"song_id", song.ID,
			"title", song.Title,
			"source_path", song.SourcePath,
			"format", outFormat,
			"copy_err", copyErr,
			"wait_err", waitErr,
			"stderr", strings.TrimSpace(stderr.String()),
		)
	}
}

func selectTranscodeProfile(reqFormat string, maxBitRate int) (muxFormat string, codecArgs []string, contentType string) {
	switch reqFormat {
	case "mp3":
		br := maxBitRate
		if br <= 0 || br > 320 {
			br = 320
		}
		return "mp3", []string{"-c:a", "libmp3lame", "-b:a", fmt.Sprintf("%dk", br)}, "audio/mpeg"
	case "opus":
		br := maxBitRate
		if br <= 0 || br > 510 {
			br = 192
		}
		return "ogg", []string{"-c:a", "libopus", "-b:a", fmt.Sprintf("%dk", br)}, "audio/ogg"
	case "aac", "m4a":
		br := maxBitRate
		if br <= 0 || br > 320 {
			br = 256
		}
		return "adts", []string{"-c:a", "aac", "-b:a", fmt.Sprintf("%dk", br)}, "audio/aac"
	case "flac":
		return "flac", []string{"-c:a", "flac"}, "audio/flac"
	default:
		if maxBitRate > 0 {
			br := maxBitRate
			if br > 320 {
				br = 320
			}
			return "mp3", []string{"-c:a", "libmp3lame", "-b:a", fmt.Sprintf("%dk", br)}, "audio/mpeg"
		}
		return "flac", []string{"-c:a", "flac"}, "audio/flac"
	}
}

func parseFloatDefault(raw string, def float64) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return def
	}
	return v
}

// limitedBuffer caps captured stderr bytes so noisy ffmpeg output cannot grow unboundedly.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if rem := l.max - l.buf.Len(); rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = l.buf.Write(p)
	}
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}
