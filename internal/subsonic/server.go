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
	"time"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
	"mini-subsonic/internal/scanner"
)

type coverCall struct {
	done chan struct{}
	err  error
}

type Server struct {
	cfg              config.Config
	store            *db.Store
	scanMgr          *scanner.Manager
	whitelist        *config.IPWhitelist
	streamSessions   *streamSessionTracker
	lyricsFlight     lyricsFlightGroup
	transcodeFlight  transcodeFlightGroup
	transcodePruneMu sync.Mutex
	cuePrefetcher    *cuePrefetcher
	lyricsProvider   LyricsProvider
	mux              *http.ServeMux

	coverMu      sync.Mutex
	coverFlights map[string]*coverCall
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
		cfg:            cfg,
		store:          store,
		scanMgr:        scanMgr,
		whitelist:      config.ParseIPWhitelist(cfg.TranscodeWhitelist),
		streamSessions: newStreamSessionTracker(),
		cuePrefetcher:  newCuePrefetcher(cuePrefetchDebounceDelay),
		lyricsProvider: newLyricsProvider(cfg.OnlineLyricsProvider, cfg.LRCLIBBaseURL, cfg.LyricaBaseURL),
		mux:            http.NewServeMux(),
		coverFlights:   make(map[string]*coverCall),
	}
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

		// With a password configured, enforce standard Subsonic auth (u, v, c + t/s or p).
		// In LAN/VPN mode (empty password) only the username parameter is required.
		if s.cfg.Password != "" {
			if u == "" || v == "" || c == "" {
				slog.Warn("user auth failed", "user", u, "client", c, "remote_addr", r.RemoteAddr, "reason", "missing required params (u, v, c)")
				s.writeResponse(w, r, errResponse(10, "Required parameter is missing (u, v, c)"))
				return
			}
			if s.cfg.Username != "" && u != s.cfg.Username {
				slog.Warn("user auth failed", "user", u, "client", c, "remote_addr", r.RemoteAddr, "reason", "wrong username or password")
				s.writeResponse(w, r, errResponse(40, "Wrong username or password"))
				return
			}
			if !verifySubsonicAuth(r, s.cfg.Password) {
				slog.Warn("user auth failed", "user", u, "client", c, "remote_addr", r.RemoteAddr, "reason", "wrong username or password")
				s.writeResponse(w, r, errResponse(40, "Wrong username or password"))
				return
			}
		} else {
			if u == "" {
				slog.Warn("user auth failed", "client", c, "remote_addr", r.RemoteAddr, "reason", "missing parameter u")
				s.writeResponse(w, r, errResponse(10, "Required parameter 'u' is missing"))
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
	if s.whitelist == nil || s.whitelist.Empty() {
		return false
	}
	return s.whitelist.ContainsIP(s.clientIP(r))
}

func secureEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
