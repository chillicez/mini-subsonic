package config

import (
	"bufio"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	TranscodeNone     = "none"
	TranscodeLossless = "lossless"
	TranscodeAll      = "all"
)

type Config struct {
	Listen                   string
	MediaRoot                string
	ReadOnly                 bool
	ConfigDir                string
	DataDir                  string
	CacheDir                 string
	ScanInterval             string
	EmbeddedCueFormats       string
	ReadExternalCue          bool
	LossyCueMinMinutes       int
	LosslessCueMinMinutes    int
	DBPath                   string
	UserDBPath               string
	CoverCacheDir            string
	TranscodeCacheDir        string
	LyricsCacheDir           string
	OnlineLyricsEnabled      bool
	OnlineLyricsProvider     string
	LRCLIBBaseURL            string
	LyricaBaseURL            string
	LogDir                   string
	LogLevel                 string
	TranscodeMode            string
	TranscodeFormat          string
	TranscodeBitRate         int
	TranscodeWhitelist       string
	TranscodeOverride        bool
	TranscodeLossyMinBitRate int
	TranscodeMpcFormat       string
	TranscodeMpcBitRate      int
	TranscodeCacheMaxMB      int
}

func Default() Config {
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, "mini-subsonic")
	return Config{
		Listen:                   "0.0.0.0:34533",
		MediaRoot:                "/music",
		ReadOnly:                 true,
		ConfigDir:                filepath.Join(base, "config"),
		DataDir:                  filepath.Join(base, "data"),
		CacheDir:                 filepath.Join(base, "cache"),
		ScanInterval:             "6h",
		EmbeddedCueFormats:       "tak,flac,wv",
		ReadExternalCue:          false,
		LossyCueMinMinutes:       30,
		LosslessCueMinMinutes:    12,
		DBPath:                   filepath.Join(base, "data", "library.db"),
		UserDBPath:               filepath.Join(base, "data", "user.db"),
		CoverCacheDir:            filepath.Join(base, "cache", "covers"),
		TranscodeCacheDir:        filepath.Join(base, "cache", "transcode"),
		LyricsCacheDir:           filepath.Join(base, "cache", "lyrics"),
		OnlineLyricsEnabled:      false,
		OnlineLyricsProvider:     "lrclib",
		LRCLIBBaseURL:            "https://lrclib.net",
		LyricaBaseURL:            "",
		LogDir:                   filepath.Join(base, "logs"),
		LogLevel:                 "info",
		TranscodeMode:            TranscodeLossless,
		TranscodeFormat:          "opus",
		TranscodeBitRate:         128,
		TranscodeOverride:        false,
		TranscodeLossyMinBitRate: 256,
		TranscodeMpcFormat:       "opus",
		TranscodeMpcBitRate:      192,
		TranscodeCacheMaxMB:      1024,
	}
}

// Load reads a simple section-based TOML config file if it exists, overlaying Default(),
// then applies MINI_SUBSONIC_* environment variable overrides.
func Load(path string) (Config, error) {
	return LoadWithOptions(path, false)
}

// LoadWithOptions loads configuration from TOML + environment variables.
// When dockerMode is true, TOML [storage], server.listen, media.root, media.read_only,
// and timezone fields are strictly ignored, and MediaRoot has NO default (must be supplied
// via MINI_SUBSONIC_MEDIA_ROOT or CLI flag).
func LoadWithOptions(path string, dockerMode bool) (Config, error) {
	cfg := Default()
	if dockerMode {
		cfg.Listen = "0.0.0.0:34533"
		cfg.MediaRoot = "/music" // Checked at startup: must be mounted as an existing directory.
		cfg.ReadOnly = true
		cfg.ConfigDir = "/config"
		cfg.DataDir = "/data"
		cfg.CacheDir = "/cache"
		cfg.LogDir = "/logs"
	}

	storageRootSet := false
	storageReadOnlySet := false
	explicitDB := false
	explicitUserDB := false
	explicitCover := false
	explicitTx := false
	explicitLyrics := false
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return cfg, err
			}
		} else {
			defer f.Close()
			section := ""
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
					section = strings.TrimSpace(line[1 : len(line)-1])
					continue
				}
				k, v, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				key := strings.TrimSpace(k)
				val := strings.TrimSpace(v)
				if idx := strings.Index(val, " #"); idx >= 0 {
					val = strings.TrimSpace(val[:idx])
				}
				val = strings.Trim(val, `"'`)

				fullKey := section + "." + key
				// In Docker mode, strictly ignore storage paths, listen port, and timezone from config.toml.
				if dockerMode && (section == "storage" || fullKey == "server.listen" || fullKey == "media.root" || fullKey == "media.read_only" || key == "tz" || key == "timezone") {
					continue
				}

				switch fullKey {
				case "server.listen":
					if val != "" {
						cfg.Listen = val
					}
				case "storage.root":
					if val != "" {
						cfg.MediaRoot = val
						storageRootSet = true
					}
				case "storage.read_only":
					cfg.ReadOnly = parseBool(val)
					storageReadOnlySet = true
				case "media.root":
					// Legacy fallback for older config.toml files when storage.root is not set.
					if !storageRootSet && val != "" {
						cfg.MediaRoot = val
					}
				case "media.read_only":
					// Legacy fallback for older config.toml files when storage.read_only is not set.
					if !storageReadOnlySet {
						cfg.ReadOnly = parseBool(val)
					}
				case "media.scan_interval":
					if val != "" {
						cfg.ScanInterval = val
					}
				case "media.embedded_cue_formats":
					cfg.EmbeddedCueFormats = val
				case "media.read_external_cue":
					cfg.ReadExternalCue = parseBool(val)
				case "media.lossy_cue_min_minutes":
					if n, err := strconv.Atoi(val); err == nil && n >= 0 {
						cfg.LossyCueMinMinutes = n
					}
				case "media.lossless_cue_min_minutes":
					if n, err := strconv.Atoi(val); err == nil && n >= 0 {
						cfg.LosslessCueMinMinutes = n
					}
				case "storage.config_dir":
					if val != "" {
						cfg.ConfigDir = val
					}
				case "storage.data_dir":
					if val != "" {
						cfg.DataDir = val
					}
				case "storage.cache_dir":
					if val != "" {
						cfg.CacheDir = val
					}
				case "storage.db_path":
					if val != "" {
						cfg.DBPath = val
						explicitDB = true
					}
				case "storage.user_db_path":
					if val != "" {
						cfg.UserDBPath = val
						explicitUserDB = true
					}
				case "storage.cover_cache_dir":
					if val != "" {
						cfg.CoverCacheDir = val
						explicitCover = true
					}
				case "storage.transcode_cache_dir":
					if val != "" {
						cfg.TranscodeCacheDir = val
						explicitTx = true
					}
				case "storage.lyrics_cache_dir":
					if val != "" {
						cfg.LyricsCacheDir = val
						explicitLyrics = true
					}
				case "lyrics.online_enabled":
					cfg.OnlineLyricsEnabled = parseBool(val)
				case "lyrics.provider":
					if val != "" {
						cfg.OnlineLyricsProvider = strings.ToLower(val)
					}
				case "lyrics.lrclib_base_url":
					if val != "" {
						cfg.LRCLIBBaseURL = strings.TrimRight(val, "/")
					}
				case "lyrics.lyrica_base_url":
					cfg.LyricaBaseURL = strings.TrimRight(val, "/")
				case "storage.log_dir":
					if val != "" {
						cfg.LogDir = val
					}
				case "storage.log_level", "logging.level", "server.log_level":
					if val != "" {
						cfg.LogLevel = val
					}
				case "transcode.mode":
					if val != "" {
						cfg.TranscodeMode = val
					}
				case "transcode.format":
					if val != "" {
						cfg.TranscodeFormat = val
					}
				case "transcode.bitrate":
					if n, err := strconv.Atoi(val); err == nil && n > 0 {
						cfg.TranscodeBitRate = n
					}
				case "transcode.whitelist":
					cfg.TranscodeWhitelist = val
				case "transcode.override":
					cfg.TranscodeOverride = parseBool(val)
				case "transcode.lossy_min_bitrate":
					if n, err := strconv.Atoi(val); err == nil && n >= 0 {
						cfg.TranscodeLossyMinBitRate = n
					}
				case "transcode.mpc_format":
					if val != "" {
						cfg.TranscodeMpcFormat = val
					}
				case "transcode.mpc_bitrate":
					if n, err := strconv.Atoi(val); err == nil && n > 0 {
						cfg.TranscodeMpcBitRate = n
					}
				case "transcode.cache_max_mb":
					if n, err := strconv.Atoi(val); err == nil && n >= 0 {
						cfg.TranscodeCacheMaxMB = n
					}
				}
			}
			if err := sc.Err(); err != nil {
				return cfg, err
			}
		}
	}

	applyEnv(&cfg)
	if !explicitDB && strings.TrimSpace(os.Getenv("MINI_SUBSONIC_DB_PATH")) == "" && cfg.DataDir != "" {
		cfg.DBPath = filepath.Join(cfg.DataDir, "library.db")
	}
	if !explicitUserDB && strings.TrimSpace(os.Getenv("MINI_SUBSONIC_USER_DB_PATH")) == "" && cfg.DataDir != "" {
		cfg.UserDBPath = filepath.Join(cfg.DataDir, "user.db")
	}
	if !explicitCover && strings.TrimSpace(os.Getenv("MINI_SUBSONIC_COVER_CACHE_DIR")) == "" && cfg.CacheDir != "" {
		cfg.CoverCacheDir = filepath.Join(cfg.CacheDir, "covers")
	}
	if !explicitTx && strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_CACHE_DIR")) == "" && cfg.CacheDir != "" {
		cfg.TranscodeCacheDir = filepath.Join(cfg.CacheDir, "transcode")
	}
	if !explicitLyrics && strings.TrimSpace(os.Getenv("MINI_SUBSONIC_LYRICS_CACHE_DIR")) == "" && cfg.CacheDir != "" {
		cfg.LyricsCacheDir = filepath.Join(cfg.CacheDir, "lyrics")
	}
	NormalizeTranscode(&cfg)
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_LISTEN")); v != "" {
		cfg.Listen = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_MEDIA_ROOT")); v != "" {
		cfg.MediaRoot = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_CONFIG_DIR")); v != "" {
		cfg.ConfigDir = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_DATA_DIR")); v != "" {
		cfg.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_CACHE_DIR")); v != "" {
		cfg.CacheDir = v
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_SCAN_INTERVAL"); ok {
		if s := strings.TrimSpace(v); s != "" {
			cfg.ScanInterval = s
		}
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_EMBEDDED_CUE_FORMATS"); ok {
		cfg.EmbeddedCueFormats = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_READ_EXTERNAL_CUE"); ok {
		cfg.ReadExternalCue = parseBool(v)
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			cfg.LossyCueMinMinutes = n
		}
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_LOSSLESS_CUE_MIN_MINUTES"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			cfg.LosslessCueMinMinutes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_DB_PATH")); v != "" {
		cfg.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_USER_DB_PATH")); v != "" {
		cfg.UserDBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_COVER_CACHE_DIR")); v != "" {
		cfg.CoverCacheDir = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_CACHE_DIR")); v != "" {
		cfg.TranscodeCacheDir = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_LYRICS_CACHE_DIR")); v != "" {
		cfg.LyricsCacheDir = v
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_ONLINE_LYRICS_ENABLED"); ok {
		cfg.OnlineLyricsEnabled = parseBool(v)
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER")); v != "" {
		cfg.OnlineLyricsProvider = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_LRCLIB_BASE_URL")); v != "" {
		cfg.LRCLIBBaseURL = strings.TrimRight(v, "/")
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_LYRICA_BASE_URL"); ok {
		cfg.LyricaBaseURL = strings.TrimRight(strings.TrimSpace(v), "/")
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_LOG_DIR")); v != "" {
		cfg.LogDir = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_LOG_LEVEL")); v != "" {
		cfg.LogLevel = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_MODE")); v != "" {
		cfg.TranscodeMode = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_FORMAT")); v != "" {
		cfg.TranscodeFormat = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_BITRATE")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.TranscodeBitRate = n
		}
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_TRANSCODE_WHITELIST"); ok {
		cfg.TranscodeWhitelist = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_TRANSCODE_OVERRIDE"); ok {
		cfg.TranscodeOverride = parseBool(v)
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_TRANSCODE_LOSSY_MIN_BITRATE"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			cfg.TranscodeLossyMinBitRate = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_MPC_FORMAT")); v != "" {
		cfg.TranscodeMpcFormat = v
	}
	if v := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_TRANSCODE_MPC_BITRATE")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.TranscodeMpcBitRate = n
		}
	}
	if v, ok := os.LookupEnv("MINI_SUBSONIC_TRANSCODE_CACHE_MAX_MB"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			cfg.TranscodeCacheMaxMB = n
		}
	}
}

func NormalizeTranscode(cfg *Config) {
	switch strings.ToLower(strings.TrimSpace(cfg.TranscodeMode)) {
	case TranscodeNone, "off", "false":
		cfg.TranscodeMode = TranscodeNone
	case TranscodeAll:
		cfg.TranscodeMode = TranscodeAll
	default:
		cfg.TranscodeMode = TranscodeLossless
	}

	switch strings.ToLower(strings.TrimSpace(cfg.TranscodeFormat)) {
	case "opus":
		cfg.TranscodeFormat = "opus"
	case "mp3":
		cfg.TranscodeFormat = "mp3"
	default:
		// Fallback to mp3 for unknown formats
		cfg.TranscodeFormat = "mp3"
	}

	if cfg.TranscodeBitRate <= 0 {
		cfg.TranscodeBitRate = 128
	}

	if cfg.TranscodeLossyMinBitRate < 0 {
		cfg.TranscodeLossyMinBitRate = 256
	}

	switch strings.ToLower(strings.TrimSpace(cfg.TranscodeMpcFormat)) {
	case "mp3":
		cfg.TranscodeMpcFormat = "mp3"
	case "mpc":
		cfg.TranscodeMpcFormat = "mpc"
	case "opus":
		cfg.TranscodeMpcFormat = "opus"
	default:
		cfg.TranscodeMpcFormat = "opus"
	}

	if cfg.TranscodeMpcBitRate <= 0 {
		cfg.TranscodeMpcBitRate = 192
	}

}

// ParseScanInterval parses ScanInterval into a time.Duration.
// Returns (0, true) when explicitly disabled ("0", "0s", "off", "false").
// Returns (6h, false) if invalid.
func (c Config) ParseScanInterval() (time.Duration, bool) {
	s := strings.ToLower(strings.TrimSpace(c.ScanInterval))
	switch s {
	case "0", "0s", "0m", "0h", "off", "false", "disabled":
		return 0, true
	case "":
		return 6 * time.Hour, true
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 6 * time.Hour, false
	}
	return d, true
}

// IPWhitelist matches client IPs against comma-separated IP addresses and CIDR ranges.
type IPWhitelist struct {
	prefixes []netip.Prefix
}

func ParseIPWhitelist(raw string) *IPWhitelist {
	wl := &IPWhitelist{}
	for _, part := range strings.Split(raw, ",") {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				slog.Warn("invalid transcode whitelist CIDR ignored", "entry", item, "err", err)
				continue
			}
			// Normalize host bits (e.g. 172.20.0.0/12 -> 172.16.0.0/12) and unmap IPv4-in-IPv6.
			p = p.Masked()
			if p.Addr().Is4In6() {
				bits := p.Bits() - 96
				if bits < 0 {
					bits = 0
				}
				p = netip.PrefixFrom(p.Addr().Unmap(), bits).Masked()
			}
			wl.prefixes = append(wl.prefixes, p)
		} else {
			addr, err := netip.ParseAddr(item)
			if err != nil {
				slog.Warn("invalid transcode whitelist IP ignored", "entry", item, "err", err)
				continue
			}
			addr = addr.Unmap()
			wl.prefixes = append(wl.prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return wl
}

func (w *IPWhitelist) Empty() bool {
	return w == nil || len(w.prefixes) == 0
}

func (w *IPWhitelist) ContainsIP(ipStr string) bool {
	if w == nil || len(w.prefixes) == 0 {
		return false
	}
	ipStr = strings.TrimSpace(ipStr)
	if host, _, err := net.SplitHostPort(ipStr); err == nil {
		ipStr = host
	}
	ipStr = strings.Trim(ipStr, "[]")
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range w.prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ParseEmbeddedCueFormats returns a lowercase set of audio suffixes (without leading dot)
// for which embedded CUESHEET parsing is enabled. Empty string disables embedded CUE checks.
func ParseEmbeddedCueFormats(raw string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		f := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), ".")))
		if f != "" {
			out[f] = true
		}
	}
	return out
}

func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// EffectiveUserDBPath returns UserDBPath if explicitly configured, otherwise user.db alongside DBPath.
func (c Config) EffectiveUserDBPath() string {
	if strings.TrimSpace(c.UserDBPath) != "" {
		return c.UserDBPath
	}
	return filepath.Join(filepath.Dir(c.DBPath), "user.db")
}
