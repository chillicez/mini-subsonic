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
	"sync"
	"time"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
)

const (
	streamStickyTTL            = 5 * time.Minute
	streamStickyMaxPerClient   = 16
	streamStickyGlobalMaxItems = 2048
)

type streamSessionKey struct {
	user   string
	client string
	songID int64
}

type streamSessionEntry struct {
	direct     bool
	reqFormat  string
	maxBitRate int
	expiresAt  time.Time
}

type streamSessionTracker struct {
	mu    sync.Mutex
	items map[streamSessionKey]streamSessionEntry
}

func newStreamSessionTracker() *streamSessionTracker {
	return &streamSessionTracker{
		items: make(map[streamSessionKey]streamSessionEntry),
	}
}

func (t *streamSessionTracker) Get(user, client string, songID int64, now time.Time) (streamSessionEntry, bool) {
	if t == nil {
		return streamSessionEntry{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	k := streamSessionKey{user: user, client: client, songID: songID}
	e, ok := t.items[k]
	if !ok {
		return streamSessionEntry{}, false
	}
	if now.After(e.expiresAt) {
		delete(t.items, k)
		return streamSessionEntry{}, false
	}
	return e, true
}

func (t *streamSessionTracker) Put(user, client string, songID int64, direct bool, reqFormat string, maxBitRate int, now time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	k := streamSessionKey{user: user, client: client, songID: songID}
	t.items[k] = streamSessionEntry{
		direct:     direct,
		reqFormat:  reqFormat,
		maxBitRate: maxBitRate,
		expiresAt:  now.Add(streamStickyTTL),
	}

	// Prune expired entries and cap per-(user, client) active tracks (for multi-track pre-caching).
	var clientKeys []streamSessionKey
	for ek, ev := range t.items {
		if now.After(ev.expiresAt) {
			delete(t.items, ek)
			continue
		}
		if ek.user == user && ek.client == client {
			clientKeys = append(clientKeys, ek)
		}
	}
	for len(clientKeys) > streamStickyMaxPerClient {
		oldestIdx := 0
		for i := 1; i < len(clientKeys); i++ {
			if t.items[clientKeys[i]].expiresAt.Before(t.items[clientKeys[oldestIdx]].expiresAt) {
				oldestIdx = i
			}
		}
		delete(t.items, clientKeys[oldestIdx])
		clientKeys = append(clientKeys[:oldestIdx], clientKeys[oldestIdx+1:]...)
	}
	if len(t.items) > streamStickyGlobalMaxItems {
		var oldestKey streamSessionKey
		var oldestTime time.Time
		first := true
		for ek, ev := range t.items {
			if first || ev.expiresAt.Before(oldestTime) {
				oldestKey = ek
				oldestTime = ev.expiresAt
				first = false
			}
		}
		if !first {
			delete(t.items, oldestKey)
		}
	}
}

// hasPositiveByteRange returns true when the request carries a byte Range starting past 0
// (e.g. "Range: bytes=2097152-"), indicating a mid-track resume or seek on a direct stream.
func hasPositiveByteRange(r *http.Request) bool {
	hdr := strings.TrimSpace(r.Header.Get("Range"))
	if !strings.HasPrefix(strings.ToLower(hdr), "bytes=") {
		return false
	}
	spec := strings.TrimSpace(hdr[6:])
	if first, _, ok := strings.Cut(spec, ","); ok {
		spec = strings.TrimSpace(first)
	}
	startStr, _, ok := strings.Cut(spec, "-")
	if !ok || strings.TrimSpace(startStr) == "" {
		return false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	return err == nil && start > 0
}

func (s *Server) policyTranscodeTarget(song db.SongRecord) (format string, bitRate int) {
	if s.needsLossyCompatTranscode(song.Suffix) && s.currentCfg().TranscodeMode != config.TranscodeAll {
		return s.currentCfg().TranscodeMpcFormat, s.currentCfg().TranscodeMpcBitRate
	}
	if s.currentCfg().TranscodeMode == config.TranscodeNone {
		if needsLosslessDecode(song.Suffix) {
			return "flac", 0
		}
		if song.IsCueTrack {
			if isLosslessSong(song) {
				return "flac", 0
			}
			// Lossy CUE track under mode=none: stream-copy source format (no re-encode).
			return "", 0
		}
	}
	return s.currentCfg().TranscodeFormat, s.currentCfg().TranscodeBitRate
}

func directFileETag(song *db.SongRecord, size int64, mtime time.Time) string {
	return fmt.Sprintf(`"raw-%d-%d-%d"`, song.ID, mtime.Unix(), size)
}

func transcodeStreamETag(song *db.SongRecord, outFormat string, maxBitRate int) string {
	return fmt.Sprintf(`"tx-%d-%s-%d"`, song.ID, outFormat, maxBitRate)
}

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
	if r.Method == http.MethodGet {
		s.cuePrefetcher.NoteStreamActivity(user, client, song.ID)
	}

	reqFormat := strings.ToLower(strings.TrimSpace(r.FormValue("format")))
	maxBitRate := parseIntDefault(r.FormValue("maxBitRate"), 0)
	timeOffset := parseFloatDefault(r.FormValue("timeOffset"), 0)
	if timeOffset < 0 {
		timeOffset = 0
	}

	explicitClientParams := reqFormat != "" || maxBitRate > 0
	whitelisted := s.isWhitelisted(r)
	positiveRange := hasPositiveByteRange(r)
	isMpc := s.needsLossyCompatTranscode(song.Suffix)
	directCapable := !song.IsCueTrack && !needsLosslessDecode(song.Suffix) && !isMpc && timeOffset == 0
	now := time.Now()

	// Sticky per-(user, client, song_id) session: keeps in-progress or pre-cached tracks
	// on the same format across Wi-Fi <-> cellular IP switches without overriding explicit
	// client params or bypassing policy on fresh non-Range GET requests.
	stickyHit := false
	if !explicitClientParams {
		if sess, ok := s.streamSessions.Get(user, client, song.ID, now); ok {
			if sess.direct && directCapable {
				if positiveRange {
					stickyHit = true
					reqFormat = ""
					maxBitRate = 0
				}
			} else {
				stickyHit = true
				reqFormat = sess.reqFormat
				maxBitRate = sess.maxBitRate
			}
		}
	}

	if !stickyHit {
		if !whitelisted {
			policyHit := s.shouldTranscodeSong(*song)
			policyFmt, policyBR := s.policyTranscodeTarget(*song)
			if policyHit {
				if !explicitClientParams {
					// Allow mid-track / pre-cached raw byte-range continuation to finish cleanly.
					if positiveRange && directCapable {
						reqFormat = ""
						maxBitRate = 0
					} else {
						reqFormat = policyFmt
						maxBitRate = policyBR
					}
				} else if s.currentCfg().TranscodeOverride {
					// Lower-bound override: enforce server policy when client asks for raw/higher tier,
					// while respecting a client's explicit lossy format and any lower maxBitRate.
					if policyFmt == "flac" {
						if !isLossyFormat(reqFormat) {
							reqFormat = "flac"
							maxBitRate = 0
						}
					} else if positiveRange && directCapable {
						reqFormat = ""
						maxBitRate = 0
					} else {
						if !isLossyFormat(reqFormat) {
							reqFormat = policyFmt
						}
						if maxBitRate <= 0 || (policyBR > 0 && maxBitRate > policyBR) {
							maxBitRate = policyBR
						}
					}
				}
			} else if !explicitClientParams && song.IsCueTrack && !isLosslessSong(*song) {
				// Lossy CUE mix under lossless-only/none mode: stream-copy source format.
				reqFormat = ""
				maxBitRate = 0
			}
		} else {
			if isMpc && (!explicitClientParams || reqFormat == "" || reqFormat == "raw") {
				reqFormat = s.currentCfg().TranscodeMpcFormat
				maxBitRate = s.currentCfg().TranscodeMpcBitRate
			} else if (song.IsCueTrack || needsLosslessDecode(song.Suffix)) && !explicitClientParams {
				if isLosslessSong(*song) {
					reqFormat = "flac"
				} else {
					// Lossy CUE mix on LAN: stream-copy source format (no forced mp3 re-encode).
					reqFormat = ""
					maxBitRate = 0
				}
			}
		}
	}

	// Intercept lossy-to-lossless/unsupported stream requests to prevent 3-4x bandwidth/cache bloat
	// (e.g. clients requesting format=flac/wav/mpc for lossy sources).
	if !isLosslessSong(*song) && isDisallowedLossyTarget(reqFormat, song.Suffix, isMpc) {
		if isMpc {
			if whitelisted {
				reqFormat = s.currentCfg().TranscodeMpcFormat
				maxBitRate = s.currentCfg().TranscodeMpcBitRate
			} else {
				reqFormat, maxBitRate = s.policyTranscodeTarget(*song)
			}
		} else {
			reqFormat = s.currentCfg().TranscodeFormat
			maxBitRate = s.currentCfg().TranscodeBitRate
		}
		slog.Info("intercepted lossy-to-flac stream request",
			"user", user,
			"client", client,
			"song_id", song.ID,
			"source_suffix", song.Suffix,
			"whitelisted", whitelisted,
			"target_format", reqFormat,
			"target_bitrate_kbps", maxBitRate,
		)
	}

	// Skip lossy-to-lossy re-encoding when source bitrate is below TranscodeLossyMinBitRate
	// (exempting .mpc, same-format lossy CUE stream-copy slices, and timeOffset seeks).
	noDownscale := maxBitRate <= 0 || (song.BitRate > 0 && maxBitRate >= song.BitRate)
	isSameFormatLossyCueCopy := song.IsCueTrack && !isLosslessSong(*song) &&
		(reqFormat == "raw" || ((reqFormat == "" || strings.EqualFold(reqFormat, song.Suffix)) && noDownscale))
	wantsLossyReencode := !isLosslessSong(*song) && !isMpc && timeOffset == 0 && !isSameFormatLossyCueCopy &&
		((reqFormat != "" && reqFormat != "raw") || (maxBitRate > 0 && (song.BitRate == 0 || maxBitRate < song.BitRate)))
	if wantsLossyReencode && s.shouldSkipLossyReencode(*song) {
		if song.IsCueTrack {
			reqFormat = "raw"
		} else {
			reqFormat = ""
		}
		maxBitRate = 0
		noDownscale = true
	}

	// When a client requests a lower maxBitRate on a lossy source without specifying format,
	// transcode using the configured transcode format instead of silently stream-copying.
	if !isLosslessSong(*song) && reqFormat == "" && maxBitRate > 0 && (song.BitRate == 0 || maxBitRate < song.BitRate) {
		reqFormat = s.currentCfg().TranscodeFormat
	}

	sameLosslessDirect := isLosslessSong(*song) && reqFormat != "" && strings.EqualFold(reqFormat, song.Suffix)
	sameFormatDirect := !song.IsCueTrack && !needsLosslessDecode(song.Suffix) && !isMpc && timeOffset == 0 &&
		reqFormat != "" && strings.EqualFold(reqFormat, song.Suffix) && (noDownscale || sameLosslessDirect)

	needsSliceOrTranscode := song.IsCueTrack ||
		needsLosslessDecode(song.Suffix) ||
		isMpc ||
		timeOffset > 0 ||
		(!sameFormatDirect && reqFormat != "" && reqFormat != "raw") ||
		(!sameLosslessDirect && maxBitRate > 0 && (song.BitRate == 0 || maxBitRate < song.BitRate))

	// Record sticky delivery decision on actual GET requests.
	if r.Method != http.MethodHead && (!explicitClientParams || s.currentCfg().TranscodeOverride) {
		s.streamSessions.Put(user, client, song.ID, !needsSliceOrTranscode, reqFormat, maxBitRate, now)
	}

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
			"sticky", stickyHit,
			"format", song.Suffix,
			"range", r.Header.Get("Range"),
		)
		s.serveDirectFile(w, r, song, user, client)
		return
	}

	s.streamWithFFmpeg(w, r, song, user, client, whitelisted, stickyHit, reqFormat, maxBitRate, timeOffset)
}

type playbackLogWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (lw *playbackLogWriter) WriteHeader(code int) {
	if lw.status == 0 {
		lw.status = code
	}
	lw.ResponseWriter.WriteHeader(code)
}

func (lw *playbackLogWriter) Write(p []byte) (int, error) {
	if lw.status == 0 {
		lw.status = http.StatusOK
	}
	n, err := lw.ResponseWriter.Write(p)
	lw.bytes += int64(n)
	return n, err
}

func (lw *playbackLogWriter) Unwrap() http.ResponseWriter {
	return lw.ResponseWriter
}

func (lw *playbackLogWriter) Flush() {
	if fl, ok := lw.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (lw *playbackLogWriter) ReadFrom(r io.Reader) (int64, error) {
	if lw.status == 0 {
		lw.status = http.StatusOK
	}
	if rf, ok := lw.ResponseWriter.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(r)
		lw.bytes += n
		return n, err
	}
	n, err := io.Copy(lw.ResponseWriter, r)
	lw.bytes += n
	return n, err
}

func (s *Server) serveDirectFile(w http.ResponseWriter, r *http.Request, song *db.SongRecord, user, client string) {
	start := time.Now()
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

	lw := &playbackLogWriter{ResponseWriter: w}
	lw.Header().Set("Content-Type", song.ContentType)
	lw.Header().Set("ETag", directFileETag(song, st.Size(), st.ModTime()))
	lw.Header().Set("Cache-Control", "private, no-transform")
	http.ServeContent(lw, r, filepath.Base(song.SourcePath), st.ModTime(), f)

	status := lw.status
	if status == 0 {
		status = http.StatusOK
	}
	slog.Info("user playback done",
		"user", user,
		"client", client,
		"remote_addr", r.RemoteAddr,
		"song_id", song.ID,
		"mode", "direct",
		"status", status,
		"bytes", lw.bytes,
		"duration_ms", time.Since(start).Milliseconds(),
		"range", r.Header.Get("Range"),
		"canceled", r.Context().Err() != nil,
	)
}

func (s *Server) streamWithFFmpeg(w http.ResponseWriter, r *http.Request, song *db.SongRecord, user, client string, whitelisted, stickyHit bool, reqFormat string, maxBitRate int, timeOffset float64) {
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

	outFormat, codecArgs, contentType := selectStreamProfile(song, reqFormat, maxBitRate)
	// Avoid +faststart when streaming mp4 directly to a non-seekable pipe.
	if outFormat == "mp4" && !useCachePipeSafe(timeOffset, s.currentCfg().TranscodeCacheDir, s.currentCfg().TranscodeCacheMaxMB) {
		codecArgs = replaceFaststartForPipe(codecArgs)
	}
	// Normalize effective cache/ETag bitrate to 0 for stream-copy and lossless outputs
	// so identical lossy CUE slices never duplicate across different client maxBitRate values.
	cacheBR := maxBitRate
	if isStreamCopyArgs(codecArgs) || outFormat == "flac" {
		cacheBR = 0
	}
	etag := transcodeStreamETag(song, outFormat, cacheBR)

	useCache := useCachePipeSafe(timeOffset, s.currentCfg().TranscodeCacheDir, s.currentCfg().TranscodeCacheMaxMB)

	// HEAD requests only probe headers; if cached file exists, serve exact Content-Length & Accept-Ranges: bytes.
	if r.Method == http.MethodHead {
		if useCache {
			if cp := s.transcodeCachePath(song, outFormat, cacheBR); cp != "" {
				if s.serveCachedTranscodeFile(w, r, cp, contentType, etag) {
					return
				}
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("ETag", etag)
			w.Header().Set("Cache-Control", "private, no-transform")
			w.Header().Set("Accept-Ranges", "bytes")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Accept-Ranges", "none")
		w.WriteHeader(http.StatusOK)
		return
	}

	logBitRate := cacheBR

	// File-backed transcode/CUE cache: enables exact Content-Length, Accept-Ranges: bytes (206),
	// and full seekbar support in Android ExoPlayer (Symfonium / SubsonicPlayer).
	if useCache {
		cachePath, cacheHit, err := s.ensureTranscodedCacheFile(song, outFormat, codecArgs, cacheBR, effectiveStart, effectiveDur)
		if err == nil {
			slog.Info("user playback",
				"user", user,
				"client", client,
				"remote_addr", r.RemoteAddr,
				"song_id", song.ID,
				"title", song.Title,
				"artist", song.Artist,
				"album", song.Album,
				"mode", "transcode-cache",
				"cache_hit", cacheHit,
				"whitelisted", whitelisted,
				"sticky", stickyHit,
				"format", outFormat,
				"bitrate_kbps", logBitRate,
				"is_cue", song.IsCueTrack,
				"range", r.Header.Get("Range"),
			)
			if s.serveCachedTranscodeFile(w, r, cachePath, contentType, etag) {
				s.maybeScheduleNextCuePrefetch(r, user, client, song, cachePath, reqFormat, maxBitRate)
				return
			}
		} else {
			slog.Warn("transcode cache build failed, falling back to live pipe",
				"song_id", song.ID, "format", outFormat, "err", err)
		}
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
		"sticky", stickyHit,
		"format", outFormat,
		"bitrate_kbps", logBitRate,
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
	w.Header().Set("ETag", etag)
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

func isStreamCopyArgs(args []string) bool {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-c:a" && args[i+1] == "copy" {
			return true
		}
	}
	return false
}

// isDisallowedLossyTarget rejects lossless and unknown/unsupported targets (e.g. flac, wav, ogg, wma,
// mpc) for lossy source files so they never fall through to FLAC.
// Same-suffix targets are permitted unless forceCompatTranscode is true (e.g. .mpc when mpc_format != "mpc").
func isDisallowedLossyTarget(reqFormat, sourceSuffix string, forceCompatTranscode bool) bool {
	f := strings.ToLower(strings.TrimSpace(reqFormat))
	if f == "" || f == "raw" {
		return false
	}
	if !forceCompatTranscode && sourceSuffix != "" && strings.EqualFold(f, strings.TrimSpace(sourceSuffix)) {
		return false
	}
	switch f {
	case "mp3", "opus", "aac", "m4a":
		return false
	default:
		return true
	}
}

func useCachePipeSafe(timeOffset float64, cacheDir string, maxMB int) bool {
	return timeOffset == 0 && strings.TrimSpace(cacheDir) != "" && maxMB > 0
}

func replaceFaststartForPipe(args []string) []string {
	out := make([]string, len(args))
	copy(out, args)
	for i := 0; i < len(out)-1; i++ {
		if out[i] == "-movflags" && strings.Contains(out[i+1], "faststart") {
			out[i+1] = "frag_keyframe+empty_moov"
		}
	}
	return out
}

// selectStreamProfile chooses the output muxer/codec for streamWithFFmpeg.
// For lossy sources (CUE or single-track timeOffset seeks) when no lossy re-encode is requested
// (e.g. format=raw, empty, or same-format at >= source bitrate), it uses stream copy (-c:a copy)
// instead of expanding a lossy source into FLAC.
func selectStreamProfile(song *db.SongRecord, reqFormat string, maxBitRate int) (muxFormat string, codecArgs []string, contentType string) {
	if song != nil && !isLosslessSong(*song) {
		sameFmt := reqFormat != "" && strings.EqualFold(reqFormat, song.Suffix)
		noDownscale := maxBitRate <= 0 || (song.BitRate > 0 && maxBitRate >= song.BitRate)
		if reqFormat == "raw" || ((reqFormat == "" || sameFmt) && noDownscale) {
			mux, args, _, ct := selectLossyCopyProfile(song)
			return mux, args, ct
		}
	}
	return selectTranscodeProfile(reqFormat, maxBitRate)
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
