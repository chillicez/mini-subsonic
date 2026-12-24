package subsonic

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
	"mini-subsonic/internal/logger"
	"mini-subsonic/internal/scanner"
)

type runtimeConfig struct {
	cfg            config.Config
	whitelist      *config.IPWhitelist
	lyricsProvider LyricsProvider
}

type coverCall struct {
	done chan struct{}
	err  error
}

type Server struct {
	rt               atomic.Pointer[runtimeConfig]
	store            *db.Store
	scanMgr          *scanner.Manager
	streamSessions   *streamSessionTracker
	lyricsFlight     lyricsFlightGroup
	transcodeFlight  transcodeFlightGroup
	transcodePruneMu sync.Mutex
	cuePrefetcher    *cuePrefetcher
	probeCache       *probeCache
	mux              *http.ServeMux

	coverMu      sync.Mutex
	coverFlights map[string]*coverCall
}

func (s *Server) runtime() *runtimeConfig {
	return s.rt.Load()
}

func (s *Server) currentCfg() config.Config {
	return s.rt.Load().cfg
}

// Reload atomically updates only ultra-low-risk runtime settings (transcode, lyrics, log_level).
// Changes to listen address, [storage] paths, or [media] scan parameters are logged as WARN and ignored.
func (s *Server) Reload(next config.Config) {
	config.NormalizeTranscode(&next)
	old := s.rt.Load()
	merged := old.cfg

	warnRestart := func(field string, oldVal, newVal any) {
		if oldVal != newVal {
			slog.Warn("config change ignored on reload (restart required)", "field", field, "current", oldVal, "requested", newVal)
		}
	}
	warnRestart("server.listen", old.cfg.Listen, next.Listen)
	warnRestart("storage.root", old.cfg.MediaRoot, next.MediaRoot)
	warnRestart("storage.read_only", old.cfg.ReadOnly, next.ReadOnly)
	warnRestart("storage.db_path", old.cfg.DBPath, next.DBPath)
	warnRestart("storage.user_db_path", old.cfg.UserDBPath, next.UserDBPath)
	warnRestart("storage.cover_cache_dir", old.cfg.CoverCacheDir, next.CoverCacheDir)
	warnRestart("storage.transcode_cache_dir", old.cfg.TranscodeCacheDir, next.TranscodeCacheDir)
	warnRestart("storage.lyrics_cache_dir", old.cfg.LyricsCacheDir, next.LyricsCacheDir)
	warnRestart("storage.log_dir", old.cfg.LogDir, next.LogDir)
	warnRestart("media.scan_interval", old.cfg.ScanInterval, next.ScanInterval)
	warnRestart("media.embedded_cue_formats", old.cfg.EmbeddedCueFormats, next.EmbeddedCueFormats)
	warnRestart("media.read_external_cue", old.cfg.ReadExternalCue, next.ReadExternalCue)
	warnRestart("media.lossy_cue_min_minutes", old.cfg.LossyCueMinMinutes, next.LossyCueMinMinutes)
	warnRestart("media.lossless_cue_min_minutes", old.cfg.LosslessCueMinMinutes, next.LosslessCueMinMinutes)

	merged.LogLevel = next.LogLevel
	merged.TranscodeMode = next.TranscodeMode
	merged.TranscodeFormat = next.TranscodeFormat
	merged.TranscodeBitRate = next.TranscodeBitRate
	merged.TranscodeWhitelist = next.TranscodeWhitelist
	merged.TranscodeOverride = next.TranscodeOverride
	merged.TranscodeLossyMinBitRate = next.TranscodeLossyMinBitRate
	merged.TranscodeMpcFormat = next.TranscodeMpcFormat
	merged.TranscodeMpcBitRate = next.TranscodeMpcBitRate
	merged.TranscodeCacheMaxMB = next.TranscodeCacheMaxMB
	merged.OnlineLyricsEnabled = next.OnlineLyricsEnabled
	merged.OnlineLyricsProvider = next.OnlineLyricsProvider
	merged.LRCLIBBaseURL = next.LRCLIBBaseURL
	merged.LyricaBaseURL = next.LyricaBaseURL

	s.rt.Store(&runtimeConfig{
		cfg:            merged,
		whitelist:      config.ParseIPWhitelist(merged.TranscodeWhitelist),
		lyricsProvider: newLyricsProvider(merged.OnlineLyricsProvider, merged.LRCLIBBaseURL, merged.LyricaBaseURL),
	})
	logger.SetLevel(merged.LogLevel)

	if merged.TranscodeCacheMaxMB > 0 && (old.cfg.TranscodeCacheMaxMB == 0 || merged.TranscodeCacheMaxMB < old.cfg.TranscodeCacheMaxMB) {
		go s.pruneTranscodeCache()
	}

	slog.Info("runtime config reloaded",
		"log_level", merged.LogLevel,
		"transcode_mode", merged.TranscodeMode,
		"transcode_format", merged.TranscodeFormat,
		"transcode_bitrate_kbps", merged.TranscodeBitRate,
		"transcode_override", merged.TranscodeOverride,
		"transcode_lossy_min_bitrate", merged.TranscodeLossyMinBitRate,
		"transcode_mpc_format", merged.TranscodeMpcFormat,
		"transcode_mpc_bitrate_kbps", merged.TranscodeMpcBitRate,
		"transcode_cache_max_mb", merged.TranscodeCacheMaxMB,
		"online_lyrics_enabled", merged.OnlineLyricsEnabled,
		"online_lyrics_provider", merged.OnlineLyricsProvider,
	)
}

func NewServer(cfg config.Config, store *db.Store, scanMgr *scanner.Manager) (*Server, error) {
	if store != nil && cfg.MediaRoot != "" {
		store.SetMediaRoot(cfg.MediaRoot)
	}
	if err := os.MkdirAll(cfg.CoverCacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create cover cache dir: %w", err)
	}
	if err := os.MkdirAll(cfg.TranscodeCacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create transcode cache dir: %w", err)
	}
	if cfg.LyricsCacheDir != "" {
		if err := os.MkdirAll(cfg.LyricsCacheDir, 0o755); err != nil {
			return nil, fmt.Errorf("create lyrics cache dir: %w", err)
		}
	}

	s := &Server{
		store:          store,
		scanMgr:        scanMgr,
		streamSessions: newStreamSessionTracker(),
		cuePrefetcher:  newCuePrefetcher(cuePrefetchDebounceDelay),
		probeCache:     newProbeCache(),
		mux:            http.NewServeMux(),
		coverFlights:   make(map[string]*coverCall),
	}
	s.rt.Store(&runtimeConfig{
		cfg:            cfg,
		whitelist:      config.ParseIPWhitelist(cfg.TranscodeWhitelist),
		lyricsProvider: newLyricsProvider(cfg.OnlineLyricsProvider, cfg.LRCLIBBaseURL, cfg.LyricaBaseURL),
	})
	s.registerRoutes()
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Add basic CORS headers for web-based Subsonic clients (e.g. Feishin Web).
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.mux.ServeHTTP(w, r)
		slog.Debug("http request", "method", r.Method, "path", r.URL.Path, "remote_addr", r.RemoteAddr, "duration", time.Since(start).Round(time.Millisecond).String())
	})
}

func (s *Server) registerRoutes() {
	s.handleRest("ping", s.handlePing)
	s.handleRest("getLicense", s.handleGetLicense)
	s.handleRest("getOpenSubsonicExtensions", s.handleGetOpenSubsonicExtensions)
	s.handleRest("getMusicFolders", s.handleGetMusicFolders)
	s.handleRest("getIndexes", s.handleGetIndexes)
	s.handleRest("getArtists", s.handleGetArtists)
	s.handleRest("getArtist", s.handleGetArtist)
	s.handleRest("getAlbum", s.handleGetAlbum)
	s.handleRest("getAlbumList", s.handleGetAlbumList)
	s.handleRest("getAlbumList2", s.handleGetAlbumList2)
	s.handleRest("getMusicDirectory", s.handleGetMusicDirectory)
	s.handleRest("getSong", s.handleGetSong)
	s.handleRest("getRandomSongs", s.handleGetRandomSongs)
	s.handleRest("getSongsByGenre", s.handleGetSongsByGenre)
	s.handleRest("getGenres", s.handleGetGenres)
	s.handleRest("getUser", s.handleGetUser)
	s.handleRest("getPlaylists", s.handleGetPlaylists)
	s.handleRest("getPlaylist", s.handleGetPlaylist)
	s.handleRest("createPlaylist", s.handleCreatePlaylist)
	s.handleRest("updatePlaylist", s.handleUpdatePlaylist)
	s.handleRest("deletePlaylist", s.handleDeletePlaylist)
	s.handleRest("getStarred", s.handleGetStarred)
	s.handleRest("getStarred2", s.handleGetStarred2)
	s.handleRest("star", s.handleStar)
	s.handleRest("unstar", s.handleUnstar)
	s.handleRest("setRating", s.handleSetRating)
	s.handleRest("scrobble", s.handleScrobble)
	s.handleRest("getInternetRadioStations", s.handleGetInternetRadioStations)
	s.handleRest("getBookmarks", s.handleGetBookmarks)
	s.handleRest("createBookmark", s.handleCreateBookmark)
	s.handleRest("deleteBookmark", s.handleDeleteBookmark)
	s.handleRest("getPlayQueue", s.handleGetPlayQueue)
	s.handleRest("savePlayQueue", s.handleSavePlayQueue)
	s.handleRest("getLyrics", s.handleGetLyrics)
	s.handleRest("getLyricsBySongId", s.handleGetLyricsBySongId)
	s.handleRest("getNowPlaying", s.handleGetNowPlaying)
	s.handleRest("getArtistInfo2", s.handleGetArtistInfo2)
	s.handleRest("getAlbumInfo2", s.handleGetAlbumInfo2)
	s.handleRest("getSimilarSongs", s.handleGetSimilarSongs)
	s.handleRest("getSimilarSongs2", s.handleGetSimilarSongs2)
	s.handleRest("getTopSongs", s.handleGetTopSongs)
	s.handleRest("search3", s.handleSearch3)
	s.handleRest("getCoverArt", s.handleGetCoverArt)
	s.handleRest("stream", s.handleStream)
	s.handleRest("download", s.handleDownload)
	s.handleRest("startScan", s.handleStartScan)
	s.handleRest("getScanStatus", s.handleGetScanStatus)

	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprintf(w, "mini-subsonic %s (Subsonic API %s / OpenSubsonic)\n", ServerVersion, APIVersion)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/rest/") {
			_ = r.ParseForm()
			slog.Warn("unhandled rest endpoint", "method", r.Method, "path", r.URL.Path, "client", r.FormValue("c"), "remote_addr", s.clientIP(r))
		}
		http.NotFound(w, r)
	})
}

func (s *Server) handleRest(name string, h http.HandlerFunc) {
	wrapped := s.withAuth(h)
	s.mux.HandleFunc("/rest/"+name, wrapped)
	s.mux.HandleFunc("/rest/"+name+".view", wrapped)
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		u := strings.TrimSpace(r.FormValue("u"))
		v := strings.TrimSpace(r.FormValue("v"))
		c := strings.TrimSpace(r.FormValue("c"))

		// Look up user in user.db on every request (WAL concurrent reads, zero reload needed).
		if u == "" {
			slog.Warn("user auth failed", "client", c, "remote_addr", r.RemoteAddr, "reason", "missing parameter u")
			s.writeResponse(w, r, errResponse(10, "Required parameter 'u' is missing"))
			return
		}
		userRec, err := s.store.GetUser(u)
		if err != nil {
			slog.Error("user auth db lookup failed", "user", u, "err", err)
			s.writeResponse(w, r, errResponse(0, "Authentication error"))
			return
		}
		if userRec == nil {
			if count, cerr := s.store.CountUsers(); cerr == nil && count == 0 {
				slog.Warn("user auth rejected (no users configured)", "user", u, "client", c, "remote_addr", r.RemoteAddr)
				s.writeResponse(w, r, errResponse(40, "No users configured; run 'mini-subsonic user add <name>'"))
				return
			}
			slog.Warn("user auth failed", "user", u, "client", c, "remote_addr", r.RemoteAddr, "reason", "wrong username or password")
			s.writeResponse(w, r, errResponse(40, "Wrong username or password"))
			return
		}
		if userRec.Password != "" {
			if v == "" || c == "" {
				slog.Warn("user auth failed", "user", u, "client", c, "remote_addr", r.RemoteAddr, "reason", "missing required params (u, v, c)")
				s.writeResponse(w, r, errResponse(10, "Required parameter is missing (u, v, c)"))
				return
			}
			if !verifySubsonicAuth(r, userRec.Password) {
				slog.Warn("user auth failed", "user", u, "client", c, "remote_addr", r.RemoteAddr, "reason", "wrong username or password")
				s.writeResponse(w, r, errResponse(40, "Wrong username or password"))
				return
			}
		}
		next(w, r)
	}
}

func verifySubsonicAuth(r *http.Request, expectedPassword string) bool {
	if t, s := r.FormValue("t"), r.FormValue("s"); t != "" && s != "" {
		sum := md5.Sum([]byte(expectedPassword + s))
		return secureEqual(hex.EncodeToString(sum[:]), strings.ToLower(t))
	}
	if p := r.FormValue("p"); p != "" {
		if strings.HasPrefix(p, "enc:") {
			decoded, err := hex.DecodeString(strings.TrimPrefix(p, "enc:"))
			if err != nil {
				return false
			}
			return secureEqual(string(decoded), expectedPassword)
		}
		return secureEqual(p, expectedPassword)
	}
	return false
}

func (s *Server) writeResponse(w http.ResponseWriter, r *http.Request, resp *Response) {
	format := strings.ToLower(strings.TrimSpace(r.FormValue("f")))
	switch format {
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(jsonEnvelope{Response: resp})
	case "jsonp":
		cb := strings.TrimSpace(r.FormValue("callback"))
		if cb == "" {
			cb = "callback"
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		b, _ := json.Marshal(jsonEnvelope{Response: resp})
		_, _ = fmt.Fprintf(w, "%s(%s);", cb, string(b))
	default:
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write([]byte(xml.Header))
		enc := xml.NewEncoder(w)
		_ = enc.Encode(resp)
	}
}

func (s *Server) clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first, _, ok := strings.Cut(xff, ","); ok {
			return strings.TrimSpace(first)
		}
		return xff
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	return r.RemoteAddr
}

func (s *Server) isWhitelisted(r *http.Request) bool {
	wl := s.runtime().whitelist
	if wl == nil || wl.Empty() {
		return false
	}
	return wl.ContainsIP(s.clientIP(r))
}

func secureEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
