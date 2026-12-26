package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
	"mini-subsonic/internal/logger"
	"mini-subsonic/internal/scanner"
	"mini-subsonic/internal/subsonic"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "scan":
		runScan(os.Args[2:])
	case "serve":
		runServe(os.Args[2:])
	case "reload":
		runReload(os.Args[2:])
	case "user":
		runUser(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: mini-subsonic <command> [flags]\n\nCommands:\n  scan    Scan media library (read-only) into SQLite database\n  serve   Start Subsonic / OpenSubsonic HTTP server\n  reload  Validate config and send SIGHUP to running serve process\n  user    Manage users in user.db (add|list|remove|passwd)\n")
}

func resolveConfigPath(flagVal string, dockerMode bool) string {
	if s := strings.TrimSpace(flagVal); s != "" {
		return s
	}
	if s := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_CONFIG_DIR")); s != "" {
		return filepath.Join(s, "config.toml")
	}
	if s := strings.TrimSpace(os.Getenv("MINI_SUBSONIC_CONFIG")); s != "" {
		return s
	}
	if dockerMode {
		return "/config/config.toml"
	}
	return ""
}

func defaultPIDPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "mini-subsonic.pid")
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.toml (optional)")
	dockerMode := fs.Bool("docker", false, "Docker mode: ignore [storage], listen, and timezone from config.toml; require MINI_SUBSONIC_MEDIA_ROOT")
	listen := fs.String("listen", "", "Override listen address (default 0.0.0.0:34533)")
	mediaRoot := fs.String("root", "", "Override media library root directory")
	dbPath := fs.String("db", "", "Override SQLite database path")
	logDir := fs.String("log-dir", "", "Override log directory path")
	scanInterval := fs.String("scan-interval", "", "Override periodic scan interval (e.g. 6h, 30m, 0 to disable)")
	embeddedCue := fs.String("embedded-cue-formats", "", "Comma-separated lossless formats to check for embedded CUE")
	readExtCue := fs.Bool("read-external-cue", false, "Look up external .cue for untagged lossless files without embedded CUE")
	lossyCueMin := fs.Int("lossy-cue-min-minutes", -1, "Split lossy mixes longer than X minutes using matching external .cue (0 disables)")
	losslessCueMin := fs.Int("lossless-cue-min-minutes", -1, "Split tagged lossless images >= X minutes using matching external .cue when read_external_cue=true (0 disables)")
	transcodeMode := fs.String("transcode-mode", "", "Override transcode mode (lossless|all|none)")
	transcodeFormat := fs.String("transcode-format", "", "Override transcode format (opus|mp3)")
	transcodeBitRate := fs.Int("transcode-bitrate", 0, "Override transcode bitrate in kbps (e.g. 128, 160)")
	transcodeWhitelist := fs.String("transcode-whitelist", "", "Comma-separated direct-play IP/CIDR whitelist")
	_ = fs.Parse(args)
	readExtCueSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "read-external-cue" {
			readExtCueSet = true
		}
	})

	resolvedCfg := resolveConfigPath(*cfgPath, *dockerMode)
	cfg, err := config.LoadWithOptions(resolvedCfg, *dockerMode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	applyFlags := func(c *config.Config) {
		if *listen != "" {
			c.Listen = *listen
		}
		if *mediaRoot != "" {
			c.MediaRoot = *mediaRoot
		}
		if *dbPath != "" {
			c.DBPath = *dbPath
			c.UserDBPath = filepath.Join(filepath.Dir(*dbPath), "user.db")
		}
		if *logDir != "" {
			c.LogDir = *logDir
		}
		if *scanInterval != "" {
			c.ScanInterval = *scanInterval
		}
		if *embeddedCue != "" {
			c.EmbeddedCueFormats = *embeddedCue
		}
		if readExtCueSet {
			c.ReadExternalCue = *readExtCue
		}
		if *lossyCueMin >= 0 {
			c.LossyCueMinMinutes = *lossyCueMin
		}
		if *losslessCueMin >= 0 {
			c.LosslessCueMinMinutes = *losslessCueMin
		}
		if *transcodeMode != "" {
			c.TranscodeMode = *transcodeMode
		}
		if *transcodeFormat != "" {
			c.TranscodeFormat = *transcodeFormat
		}
		if *transcodeBitRate > 0 {
			c.TranscodeBitRate = *transcodeBitRate
		}
		if *transcodeWhitelist != "" {
			c.TranscodeWhitelist = *transcodeWhitelist
		}
		config.NormalizeTranscode(c)
	}
	applyFlags(&cfg)

	if *dockerMode {
		st, err := os.Stat(cfg.MediaRoot)
		if err != nil || !st.IsDir() {
			fmt.Fprintf(os.Stderr, "error: media root %q is not mounted or not a directory in Docker mode (mount /path/to/music:/music:ro in compose.yml)\n", cfg.MediaRoot)
			os.Exit(1)
		}
	}

	cleanupLog, logFile, err := logger.Init(cfg.LogDir, cfg.LogLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init logger: %v\n", err)
		os.Exit(1)
	}
	defer cleanupLog()

	store, err := db.OpenWithUserDB(cfg.DBPath, cfg.EffectiveUserDBPath())
	if err != nil {
		slog.Error("open db failed", "db_path", cfg.DBPath, "err", err)
		os.Exit(1)
	}
	defer store.Close()
	store.SetMediaRoot(cfg.MediaRoot)

	scanOpts := scanner.ScanOptions{
		EmbeddedCueFormats:    config.ParseEmbeddedCueFormats(cfg.EmbeddedCueFormats),
		ReadExternalCue:       cfg.ReadExternalCue,
		LossyCueMinMinutes:    cfg.LossyCueMinMinutes,
		LosslessCueMinMinutes: cfg.LosslessCueMinMinutes,
	}
	scanMgr := scanner.NewManager(store, cfg.MediaRoot, scanOpts)
	srv, err := subsonic.NewServer(cfg, store, scanMgr)
	if err != nil {
		slog.Error("init subsonic server failed", "err", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Bind the TCP listener BEFORE writing the PID file so a second conflicting instance
	// never overwrites a live server's PID or leaves behind a stale PID file.
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		slog.Error("http listen failed", "listen", cfg.Listen, "err", err)
		os.Exit(1)
	}
	defer ln.Close()

	pidPath := defaultPIDPath(cfg.DBPath)
	myPID := strconv.Itoa(os.Getpid())
	if err := os.MkdirAll(filepath.Dir(pidPath), 0o755); err == nil {
		if err := os.WriteFile(pidPath, []byte(myPID+"\n"), 0o644); err != nil {
			slog.Warn("write pid file failed", "path", pidPath, "err", err)
		} else {
			defer func() {
				if raw, rErr := os.ReadFile(pidPath); rErr == nil && strings.TrimSpace(string(raw)) == myPID {
					_ = os.Remove(pidPath)
				}
			}()
		}
	}

	hupCh := make(chan os.Signal, 1)
	signal.Notify(hupCh, syscall.SIGHUP)
	defer signal.Stop(hupCh)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-hupCh:
				newCfg, err := config.LoadWithOptions(resolvedCfg, *dockerMode)
				if err != nil {
					slog.Error("reload config failed; keeping current config", "config", resolvedCfg, "err", err)
					continue
				}
				applyFlags(&newCfg)
				srv.Reload(newCfg)
			}
		}
	}()

	interval, validInterval := cfg.ParseScanInterval()
	if !validInterval {
		slog.Warn("invalid scan_interval, falling back to 6h", "configured", cfg.ScanInterval)
	}
	scanMgr.StartPeriodic(ctx, interval)

	// A fresh deployment has an empty library: start the initial full scan automatically.
	if n, err := store.TotalSongCount(); err == nil && n == 0 {
		slog.Info("library is empty, starting initial full scan")
		scanMgr.TriggerAsync("startup")
	}

	go func() {
		<-ctx.Done()
		slog.Info("shutting down HTTP server")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	userCount, err := store.CountUsers()
	if err != nil {
		slog.Warn("count users failed", "err", err)
	}
	authMode := fmt.Sprintf("user.db (%d user(s))", userCount)
	if userCount == 0 {
		authMode = "no users configured (scan-only mode)"
		slog.Warn("no users configured in user.db; server runs in scan-only mode until a user is added via 'mini-subsonic user add <name>'")
	}
	slog.Info("mini-subsonic server started",
		"listen", cfg.Listen,
		"docker_mode", *dockerMode,
		"config", resolvedCfg,
		"db", cfg.DBPath,
		"user_db", cfg.EffectiveUserDBPath(),
		"media_root", cfg.MediaRoot,
		"log_file", logFile,
		"auth", authMode,
		"transcode_mode", cfg.TranscodeMode,
		"transcode_format", cfg.TranscodeFormat,
		"transcode_bitrate_kbps", cfg.TranscodeBitRate,
		"transcode_whitelist", cfg.TranscodeWhitelist,
		"scan_interval", interval.String(),
		"read_external_cue", cfg.ReadExternalCue,
		"lossy_cue_min_minutes", cfg.LossyCueMinMinutes,
		"lossless_cue_min_minutes", cfg.LosslessCueMinMinutes,
	)

	if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("http server exited with error", "err", err)
		os.Exit(1)
	}
}

func runReload(args []string) {
	fs := flag.NewFlagSet("reload", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.toml (optional)")
	dockerMode := fs.Bool("docker", false, "Docker mode: ignore [storage], listen, and timezone from config.toml")
	dbPath := fs.String("db", "", "Override SQLite database path (used to locate PID file)")
	pidFile := fs.String("pid", "", "Override PID file path")
	_ = fs.Parse(args)

	resolvedCfg := resolveConfigPath(*cfgPath, *dockerMode)
	cfg, err := config.LoadWithOptions(resolvedCfg, *dockerMode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reload aborted (invalid config): %v\n", err)
		os.Exit(1)
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}

	targetPIDFile := strings.TrimSpace(*pidFile)
	if targetPIDFile == "" {
		targetPIDFile = defaultPIDPath(cfg.DBPath)
	}
	rawPID, err := os.ReadFile(targetPIDFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read pid file %q: %v\n", targetPIDFile, err)
		os.Exit(1)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || pid <= 0 {
		fmt.Fprintf(os.Stderr, "invalid pid in %q: %q\n", targetPIDFile, strings.TrimSpace(string(rawPID)))
		os.Exit(1)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		fmt.Fprintf(os.Stderr, "find process %d: %v\n", pid, err)
		os.Exit(1)
	}
	if err := proc.Signal(syscall.SIGHUP); err != nil {
		fmt.Fprintf(os.Stderr, "send SIGHUP to pid %d: %v\n", pid, err)
		os.Exit(1)
	}
	fmt.Printf("sent SIGHUP to mini-subsonic (pid=%d)\n", pid)
}

func runUser(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: mini-subsonic user <add|list|remove|passwd> [flags] [username]")
		os.Exit(2)
	}
	sub := args[0]
	fs := flag.NewFlagSet("user "+sub, flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.toml (optional)")
	dockerMode := fs.Bool("docker", false, "Docker mode: use container /data/user.db and /config/config.toml")
	dbPath := fs.String("db", "", "Override library.db path (user.db sits alongside it)")
	password := fs.String("password", "", "Password for user (empty string enables passwordless LAN/VPN login on add)")
	clearPwd := fs.Bool("clear", false, "On passwd: explicitly clear the user's password to make it passwordless")
	purge := fs.Bool("purge", false, "On remove: also delete all playlists, stars, ratings, bookmarks, stats, and queue for this user")
	_ = fs.Parse(args[1:])
	passwordSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "password" {
			passwordSet = true
		}
	})

	// Support flags both before and after the positional username.
	rest := fs.Args()
	username := ""
	if len(rest) > 0 {
		username = strings.TrimSpace(rest[0])
		if len(rest) > 1 {
			_ = fs.Parse(rest[1:])
			fs.Visit(func(f *flag.Flag) {
				if f.Name == "password" {
					passwordSet = true
				}
			})
		}
	}

	resolvedCfg := resolveConfigPath(*cfgPath, *dockerMode)
	cfg, err := config.LoadWithOptions(resolvedCfg, *dockerMode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
		cfg.UserDBPath = filepath.Join(filepath.Dir(*dbPath), "user.db")
	}

	// Open ONLY user.db so `user` CLI commands never create/touch library.db or race legacy migrations.
	store, err := db.OpenUserDBOnly(cfg.EffectiveUserDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "open db: %v\n", err)
		os.Exit(1)
	}
	defer store.Close()

	switch sub {
	case "list":
		users, err := store.ListUsers()
		if err != nil {
			fmt.Fprintf(os.Stderr, "list users: %v\n", err)
			os.Exit(1)
		}
		if len(users) == 0 {
			fmt.Println("No users configured. Run 'mini-subsonic user add <username>' to create one.")
			return
		}
		fmt.Printf("%-20s %-14s %s\n", "USERNAME", "AUTH", "CREATED_AT")
		for _, u := range users {
			mode := "password"
			if u.Password == "" {
				mode = "passwordless"
			}
			fmt.Printf("%-20s %-14s %s\n", u.Username, mode, u.CreatedAt)
		}
	case "add":
		if username == "" {
			fmt.Fprintln(os.Stderr, "Usage: mini-subsonic user add <username> [-password <pwd>]")
			os.Exit(2)
		}
		if err := store.CreateUser(username, *password); err != nil {
			fmt.Fprintf(os.Stderr, "add user: %v\n", err)
			os.Exit(1)
		}
		if *password == "" {
			fmt.Printf("Added passwordless user %q (effective immediately, no reload required)\n", username)
		} else {
			fmt.Printf("Added user %q with password (effective immediately, no reload required)\n", username)
		}
	case "passwd":
		if username == "" {
			fmt.Fprintln(os.Stderr, "Usage: mini-subsonic user passwd <username> (-password <pwd> | -clear)")
			os.Exit(2)
		}
		if !passwordSet && !*clearPwd {
			fmt.Fprintln(os.Stderr, "error: passwd requires either -password <pwd> or -clear (refusing to silently clear password)")
			os.Exit(2)
		}
		if passwordSet && *clearPwd {
			fmt.Fprintln(os.Stderr, "error: -password and -clear are mutually exclusive")
			os.Exit(2)
		}
		newPwd := *password
		if *clearPwd {
			newPwd = ""
		}
		if err := store.SetUserPassword(username, newPwd); err != nil {
			fmt.Fprintf(os.Stderr, "update password: %v\n", err)
			os.Exit(1)
		}
		if newPwd == "" {
			fmt.Printf("Cleared password for user %q (now passwordless; effective immediately)\n", username)
		} else {
			fmt.Printf("Updated password for user %q (effective immediately)\n", username)
		}
	case "remove", "rm", "del":
		if username == "" {
			fmt.Fprintln(os.Stderr, "Usage: mini-subsonic user remove <username> [-purge]")
			os.Exit(2)
		}
		if err := store.DeleteUser(username, *purge); err != nil {
			fmt.Fprintf(os.Stderr, "remove user: %v\n", err)
			os.Exit(1)
		}
		if *purge {
			fmt.Printf("Removed user %q and purged all user data (effective immediately)\n", username)
		} else {
			fmt.Printf("Removed user %q (history preserved; re-add to restore; effective immediately)\n", username)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown user command: %s\nUsage: mini-subsonic user <add|list|remove|passwd> [flags] [username]\n", sub)
		os.Exit(2)
	}
}

func runScan(args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.toml (optional)")
	dockerMode := fs.Bool("docker", false, "Docker mode: ignore [storage], listen, and timezone from config.toml; require MINI_SUBSONIC_MEDIA_ROOT")
	mediaRoot := fs.String("root", "", "Override media library root directory")
	dbPath := fs.String("db", "", "Override SQLite database path")
	logDir := fs.String("log-dir", "", "Override log directory path")
	embeddedCue := fs.String("embedded-cue-formats", "", "Comma-separated lossless formats to check for embedded CUE")
	readExtCue := fs.Bool("read-external-cue", false, "Look up external .cue for untagged lossless files without embedded CUE")
	lossyCueMin := fs.Int("lossy-cue-min-minutes", -1, "Split lossy mixes longer than X minutes using matching external .cue (0 disables)")
	losslessCueMin := fs.Int("lossless-cue-min-minutes", -1, "Split tagged lossless images >= X minutes using matching external .cue when read_external_cue=true (0 disables)")
	forceFull := fs.Bool("full", false, "Force a full re-probe of all audio files even when library.db is non-empty")
	_ = fs.Parse(args)
	readExtCueSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "read-external-cue" {
			readExtCueSet = true
		}
	})

	resolvedCfg := resolveConfigPath(*cfgPath, *dockerMode)
	cfg, err := config.LoadWithOptions(resolvedCfg, *dockerMode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	if *mediaRoot != "" {
		cfg.MediaRoot = *mediaRoot
	}
	if *dockerMode {
		st, err := os.Stat(cfg.MediaRoot)
		if err != nil || !st.IsDir() {
			fmt.Fprintf(os.Stderr, "error: media root %q is not mounted or not a directory in Docker mode (mount /path/to/music:/music:ro in compose.yml)\n", cfg.MediaRoot)
			os.Exit(1)
		}
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
		cfg.UserDBPath = filepath.Join(filepath.Dir(*dbPath), "user.db")
	}
	if *logDir != "" {
		cfg.LogDir = *logDir
	}
	if *embeddedCue != "" {
		cfg.EmbeddedCueFormats = *embeddedCue
	}
	if readExtCueSet {
		cfg.ReadExternalCue = *readExtCue
	}
	if *lossyCueMin >= 0 {
		cfg.LossyCueMinMinutes = *lossyCueMin
	}
	if *losslessCueMin >= 0 {
		cfg.LosslessCueMinMinutes = *losslessCueMin
	}

	cleanupLog, logFile, err := logger.Init(cfg.LogDir, cfg.LogLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init logger: %v\n", err)
		os.Exit(1)
	}
	defer cleanupLog()

	store, err := db.OpenWithUserDB(cfg.DBPath, cfg.EffectiveUserDBPath())
	if err != nil {
		slog.Error("open db failed", "db_path", cfg.DBPath, "err", err)
		os.Exit(1)
	}
	defer store.Close()
	store.SetMediaRoot(cfg.MediaRoot)

	jmode, _ := store.JournalMode()

	start := time.Now()
	summary, err := scanner.FullScan(store, cfg.MediaRoot, scanner.ScanOptions{EmbeddedCueFormats: config.ParseEmbeddedCueFormats(cfg.EmbeddedCueFormats), ReadExternalCue: cfg.ReadExternalCue, LossyCueMinMinutes: cfg.LossyCueMinMinutes, LosslessCueMinMinutes: cfg.LosslessCueMinMinutes, ForceFull: *forceFull})
	if err != nil {
		slog.Error("full scan failed", "media_root", cfg.MediaRoot, "err", err)
		os.Exit(1)
	}
	elapsed := time.Since(start)

	fmt.Printf("=== Scan Complete (%s) ===\n", elapsed.Round(time.Millisecond))
	fmt.Printf("Media Root   : %s (read-only)\n", cfg.MediaRoot)
	fmt.Printf("SQLite DB    : %s (journal_mode=%s)\n", cfg.DBPath, jmode)
	fmt.Printf("Log File     : %s\n", logFile)
	modeLabel := summary.Mode
	if summary.ReprobeAll {
		modeLabel += " (reprobe_all)"
	}
	fmt.Printf("Mode: %s | Scanned: %d | Skipped: %d | Failed: %d | Albums: %d | Total Songs: %d | Pruned: %d\n\n",
		modeLabel, summary.ScannedFiles, summary.SkippedFiles, summary.FailedFiles, summary.TotalAlbums, summary.TotalSongs, summary.DeletedSongs)

	albums, err := store.ListAlbums()
	if err != nil {
		slog.Error("list albums failed", "err", err)
		os.Exit(1)
	}

	fmt.Println("=== Albums ===")
	for i, a := range albums {
		coverInfo := a.CoverSourceType
		if a.CoverSourcePath != "" {
			coverInfo = fmt.Sprintf("%s (%s)", a.CoverSourceType, filepath.Base(a.CoverSourcePath))
		}
		fmt.Printf("[%d] %s\n", i+1, a.Name)
		fmt.Printf("    Artist : %s | Year: %d | Genre: %s\n", a.ArtistName, a.Year, a.Genre)
		fmt.Printf("    Tracks : %d | Duration: %s | Cover: %s\n", a.SongCount, formatSec(a.DurationSec), coverInfo)
		fmt.Printf("    Dir    : %s\n", a.DirPath)
	}

	for _, a := range albums {
		songs, err := store.ListSongsByAlbum(a.ID)
		if err != nil {
			slog.Error("list songs failed", "album_id", a.ID, "err", err)
			os.Exit(1)
		}
		hasCue := false
		for _, s := range songs {
			if s.IsCueTrack {
				hasCue = true
				break
			}
		}
		if !hasCue {
			continue
		}
		fmt.Printf("\n=== CUE Tracks: %s (%d tracks) ===\n", a.Name, len(songs))
		for _, s := range songs {
			endVal := 0.0
			if s.EndSec.Valid {
				endVal = s.EndSec.Float64
			}
			fmt.Printf("  %02d. %-30s | start=%8.3fs (%s) | end=%8.3fs (%s) | dur=%7.3fs (%s)\n",
				s.TrackNo, s.Title,
				s.StartSec, formatSec(s.StartSec),
				endVal, formatSec(endVal),
				s.DurationSec, formatSec(s.DurationSec),
			)
		}
	}
}

func formatSec(sec float64) string {
	total := int(sec + 0.5)
	m := total / 60
	s := total % 60
	return fmt.Sprintf("%02d:%02d", m, s)
}
