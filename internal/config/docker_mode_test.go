package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadWithOptionsDockerAndRaw(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "config.toml")
	content := `
[server]
listen = "127.0.0.1:44444"
tz = "America/New_York"

[logging]
level = "debug"

[storage]
root = "/srv/my-music"
read_only = false
config_dir = "/custom/config"
data_dir = "/custom/data"
cache_dir = "/custom/cache"
log_dir = "/custom/logs"

[transcode]
mode = "all"
format = "mp3"
bitrate = 192
`
	if err := os.WriteFile(cfgFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Clear relevant env vars for deterministic testing.
	for _, k := range []string{
		"MINI_SUBSONIC_LISTEN", "MINI_SUBSONIC_MEDIA_ROOT",
		"MINI_SUBSONIC_CONFIG_DIR", "MINI_SUBSONIC_DATA_DIR", "MINI_SUBSONIC_CACHE_DIR",
		"MINI_SUBSONIC_DB_PATH", "MINI_SUBSONIC_USER_DB_PATH",
		"MINI_SUBSONIC_COVER_CACHE_DIR", "MINI_SUBSONIC_TRANSCODE_CACHE_DIR", "MINI_SUBSONIC_LYRICS_CACHE_DIR",
		"MINI_SUBSONIC_LOG_DIR", "MINI_SUBSONIC_LOG_LEVEL",
		"MINI_SUBSONIC_TRANSCODE_MODE", "MINI_SUBSONIC_TRANSCODE_FORMAT", "MINI_SUBSONIC_TRANSCODE_BITRATE",
	} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}

	// 1. Raw mode reads [storage] dirs and derives standard filenames/subdirs automatically.
	rawCfg, err := LoadWithOptions(cfgFile, false)
	if err != nil {
		t.Fatal(err)
	}
	if rawCfg.Listen != "127.0.0.1:44444" || rawCfg.MediaRoot != "/srv/my-music" || rawCfg.ReadOnly {
		t.Fatalf("raw mode failed to load listen/storage: listen=%q root=%q ro=%v", rawCfg.Listen, rawCfg.MediaRoot, rawCfg.ReadOnly)
	}
	if rawCfg.DBPath != filepath.Join("/custom/data", "library.db") || rawCfg.UserDBPath != filepath.Join("/custom/data", "user.db") {
		t.Fatalf("raw mode derived db paths mismatch: db=%q user_db=%q", rawCfg.DBPath, rawCfg.UserDBPath)
	}
	if rawCfg.CoverCacheDir != filepath.Join("/custom/cache", "covers") ||
		rawCfg.TranscodeCacheDir != filepath.Join("/custom/cache", "transcode") ||
		rawCfg.LyricsCacheDir != filepath.Join("/custom/cache", "lyrics") {
		t.Fatalf("raw mode derived cache paths mismatch: covers=%q tx=%q lyrics=%q", rawCfg.CoverCacheDir, rawCfg.TranscodeCacheDir, rawCfg.LyricsCacheDir)
	}

	// 2. Docker mode ignores [storage] and server.listen, keeps fixed container paths.
	dockerCfg, err := LoadWithOptions(cfgFile, true)
	if err != nil {
		t.Fatal(err)
	}
	if dockerCfg.MediaRoot != "/music" {
		t.Fatalf("docker mode should ignore TOML storage.root and check /music, got %q", dockerCfg.MediaRoot)
	}
	if dockerCfg.Listen != "0.0.0.0:34533" ||
		dockerCfg.DBPath != filepath.Join("/data", "library.db") ||
		dockerCfg.UserDBPath != filepath.Join("/data", "user.db") ||
		dockerCfg.CoverCacheDir != filepath.Join("/cache", "covers") ||
		dockerCfg.TranscodeCacheDir != filepath.Join("/cache", "transcode") ||
		dockerCfg.LyricsCacheDir != filepath.Join("/cache", "lyrics") ||
		dockerCfg.LogDir != "/logs" {
		t.Fatalf("docker mode should keep container defaults: %+v", dockerCfg)
	}
	if dockerCfg.LogLevel != "debug" || dockerCfg.TranscodeMode != TranscodeAll || dockerCfg.TranscodeFormat != "mp3" || dockerCfg.TranscodeBitRate != 192 {
		t.Fatalf("docker mode should still read non-storage config: %+v", dockerCfg)
	}

	// 3. Docker mode accepts MINI_SUBSONIC_MEDIA_ROOT from env.
	t.Setenv("MINI_SUBSONIC_MEDIA_ROOT", "/music")
	dockerCfgEnv, err := LoadWithOptions(cfgFile, true)
	if err != nil {
		t.Fatal(err)
	}
	if dockerCfgEnv.MediaRoot != "/music" {
		t.Fatalf("docker mode env MediaRoot want /music, got %q", dockerCfgEnv.MediaRoot)
	}
}
