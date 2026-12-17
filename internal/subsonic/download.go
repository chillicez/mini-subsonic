package subsonic

import (
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"mini-subsonic/internal/db"
)

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	user := r.FormValue("u")
	client := r.FormValue("c")

	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		slog.Warn("download invalid song id", "user", user, "client", client, "raw_id", r.FormValue("id"))
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	song, err := s.store.GetSongByID(id)
	if err != nil {
		slog.Error("download db lookup failed", "user", user, "song_id", id, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if song == nil {
		slog.Warn("download song not found", "user", user, "client", client, "song_id", id)
		s.writeResponse(w, r, errResponse(70, "Song not found"))
		return
	}

	// Single-track file: serve the original audio file directly.
	if !song.IsCueTrack {
		s.downloadDirectFile(w, r, song, user, client)
		return
	}

	// Whole-disc CUE track: slice lossless to FLAC, or lossy via ffmpeg stream copy.
	s.downloadCueTrack(w, r, song, user, client)
}

func (s *Server) downloadDirectFile(w http.ResponseWriter, r *http.Request, song *db.SongRecord, user, client string) {
	f, err := os.Open(song.SourcePath)
	if err != nil {
		slog.Error("download open media file failed", "user", user, "song_id", song.ID, "source_path", song.SourcePath, "err", err)
		s.writeResponse(w, r, errResponse(70, "Media file not found"))
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		slog.Error("download stat media file failed", "user", user, "song_id", song.ID, "source_path", song.SourcePath, "err", err)
		s.writeResponse(w, r, errResponse(70, "Media file stat failed"))
		return
	}

	filename := filepath.Base(song.SourcePath)
	slog.Info("user download",
		"user", user,
		"client", client,
		"remote_addr", r.RemoteAddr,
		"song_id", song.ID,
		"title", song.Title,
		"mode", "direct",
		"format", song.Suffix,
		"filename", filename,
	)

	w.Header().Set("Content-Type", song.ContentType)
	setAttachmentHeader(w, filename)
	http.ServeContent(w, r, filename, st.ModTime(), f)
}

func (s *Server) downloadCueTrack(w http.ResponseWriter, r *http.Request, song *db.SongRecord, user, client string) {
	if _, err := os.Stat(song.SourcePath); err != nil {
		slog.Error("download source file unreadable", "user", user, "song_id", song.ID, "source_path", song.SourcePath, "err", err)
		s.writeResponse(w, r, errResponse(70, "Media file not found"))
		return
	}

	effectiveStart := song.StartSec
	var effectiveDur float64
	if song.EndSec.Valid && song.EndSec.Float64 > effectiveStart {
		effectiveDur = song.EndSec.Float64 - effectiveStart
	} else {
		effectiveDur = song.DurationSec
	}
	if effectiveDur <= 0 {
		slog.Error("download invalid CUE track range", "user", user, "song_id", song.ID, "start_sec", effectiveStart, "duration_sec", effectiveDur)
		s.writeResponse(w, r, errResponse(0, "Invalid CUE track range"))
		return
	}

	var (
		mode        string
		muxFormat   string
		codecArgs   []string
		ext         string
		contentType string
	)
	if isLosslessSong(*song) {
		mode = "cue-flac"
		muxFormat = "flac"
		codecArgs = []string{"-c:a", "flac"}
		ext = "flac"
		contentType = "audio/flac"
	} else {
		mode = "cue-copy"
		muxFormat, codecArgs, ext, contentType = selectLossyCopyProfile(song)
	}

	filename := buildDownloadFilename(song, ext)

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", contentType)
		setAttachmentHeader(w, filename)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}

	slog.Info("user download",
		"user", user,
		"client", client,
		"remote_addr", r.RemoteAddr,
		"song_id", song.ID,
		"title", song.Title,
		"mode", mode,
		"format", muxFormat,
		"start_sec", effectiveStart,
		"duration_sec", effectiveDur,
		"filename", filename,
	)

	// Write sliced output to a temporary seekable file so FLAC STREAMINFO duration,
	// MP4/M4A moov atoms, and HTTP Content-Length are all accurate for downloaded files.
	tmpFile, err := os.CreateTemp("", "mini-subsonic-dl-*."+ext)
	if err != nil {
		slog.Error("download create temp file failed", "user", user, "song_id", song.ID, "err", err)
		s.writeResponse(w, r, errResponse(0, "Failed to allocate temp file"))
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	args := []string{"-v", "error", "-y"}
	if effectiveStart > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", effectiveStart))
	}
	args = append(args, "-i", song.SourcePath)
	args = append(args, "-t", fmt.Sprintf("%.3f", effectiveDur))
	args = append(args, "-map", "0:a:0", "-vn", "-map_metadata", "-1")
	args = append(args, buildFFmpegMetadataArgs(song)...)
	args = append(args, codecArgs...)
	args = append(args, "-f", muxFormat, tmpPath)

	cmd := exec.CommandContext(r.Context(), "ffmpeg", args...)
	stderr := &limitedBuffer{max: 8192}
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if r.Context().Err() != nil {
			slog.Info("user download canceled", "user", user, "song_id", song.ID, "title", song.Title)
			return
		}
		slog.Error("download ffmpeg error",
			"user", user,
			"song_id", song.ID,
			"title", song.Title,
			"source_path", song.SourcePath,
			"mode", mode,
			"format", muxFormat,
			"err", err,
			"stderr", strings.TrimSpace(stderr.String()),
		)
		s.writeResponse(w, r, errResponse(0, "Failed to slice track for download"))
		return
	}

	outF, err := os.Open(tmpPath)
	if err != nil {
		slog.Error("download open temp output failed", "user", user, "song_id", song.ID, "err", err)
		s.writeResponse(w, r, errResponse(0, "Failed to read sliced file"))
		return
	}
	defer outF.Close()

	st, err := outF.Stat()
	if err != nil {
		slog.Error("download stat temp output failed", "user", user, "song_id", song.ID, "err", err)
		s.writeResponse(w, r, errResponse(0, "Failed to stat sliced file"))
		return
	}

	w.Header().Set("Content-Type", contentType)
	setAttachmentHeader(w, filename)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filename, st.ModTime(), outF)
}

func selectLossyCopyProfile(song *db.SongRecord) (muxFormat string, codecArgs []string, ext string, contentType string) {
	suffix := strings.ToLower(strings.TrimSpace(song.Suffix))
	switch suffix {
	case "mp3":
		return "mp3", []string{"-c:a", "copy"}, "mp3", "audio/mpeg"
	case "opus":
		return "ogg", []string{"-c:a", "copy"}, "opus", "audio/ogg"
	case "aac":
		return "adts", []string{"-c:a", "copy"}, "aac", "audio/aac"
	case "m4a":
		return "mp4", []string{"-c:a", "copy", "-movflags", "+faststart"}, "m4a", "audio/mp4"
	default:
		if suffix == "" {
			suffix = "mp3"
		}
		ct := song.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		return suffix, []string{"-c:a", "copy"}, suffix, ct
	}
}

func buildFFmpegMetadataArgs(song *db.SongRecord) []string {
	var args []string
	add := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			args = append(args, "-metadata", k+"="+v)
		}
	}
	add("title", song.Title)
	add("artist", song.Artist)
	add("album", song.Album)
	add("album_artist", song.AlbumArtist)
	if song.TrackNo > 0 {
		add("track", strconv.Itoa(song.TrackNo))
	}
	if song.DiscNo > 0 {
		add("disc", strconv.Itoa(song.DiscNo))
	}
	if song.Year > 0 {
		add("date", strconv.Itoa(song.Year))
	}
	add("genre", song.Genre)
	return args
}

func buildDownloadFilename(song *db.SongRecord, ext string) string {
	title := sanitizeFilename(song.Title)
	if title == "" {
		title = fmt.Sprintf("track_%d", song.ID)
	}
	if song.TrackNo > 0 {
		return fmt.Sprintf("%02d - %s.%s", song.TrackNo, title, ext)
	}
	return title + "." + ext
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
		"\r", " ",
		"\n", " ",
	)
	return strings.TrimSpace(replacer.Replace(name))
}

func setAttachmentHeader(w http.ResponseWriter, filename string) {
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if cd == "" {
		cd = fmt.Sprintf(`attachment; filename=%q`, filename)
	}
	w.Header().Set("Content-Disposition", cd)
}
