package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: mini-subsonic <command> [flags]\n\nCommands:\n  scan    Scan media library (read-only) into SQLite database\n  serve   Start Subsonic / OpenSubsonic HTTP server\n")
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.toml (optional)")
	listen := fs.String("listen", "", "Override listen address (default 0.0.0.0:34533)")
	mediaRoot := fs.String("root", "", "Override media library root directory")
	dbPath := fs.String("db", "", "Override SQLite database path")
	logDir := fs.String("log-dir", "", "Override log directory path")
	scanInterval := fs.String("scan-interval", "", "Override periodic scan interval (e.g. 6h, 30m, 0 to disable)")
	embeddedCue := fs.String("embedded-cue-formats", "", "Comma-separated lossless formats to check for embedded CUE")
	readExtCue := fs.Bool("read-external-cue", false, "Look up external .cue for untagged lossless files without embedded CUE")
	lossyCueMin := fs.Int("lossy-cue-min-minutes", -1, "Split lossy mixes longer than X minutes using matching external .cue (0 disables)")
	username := fs.String("username", "", "Override auth username")
	password := fs.String("password", "", "Override auth password")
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

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *mediaRoot != "" {
		cfg.MediaRoot = *mediaRoot
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}
	if *logDir != "" {
		cfg.LogDir = *logDir
	}
	if *scanInterval != "" {
		cfg.ScanInterval = *scanInterval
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
	if *username != "" {
		cfg.Username = *username
	}
	if *password != "" {
		cfg.Password = *password
	}
	if *transcodeMode != "" {
		cfg.TranscodeMode = *transcodeMode
	}
	if *transcodeFormat != "" {
		cfg.TranscodeFormat = *transcodeFormat
	}
	if *transcodeBitRate > 0 {
		cfg.TranscodeBitRate = *transcodeBitRate
	}
	if *transcodeWhitelist != "" {
		cfg.TranscodeWhitelist = *transcodeWhitelist
	}
	config.NormalizeTranscode(&cfg)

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
		EmbeddedCueFormats: config.ParseEmbeddedCueFormats(cfg.EmbeddedCueFormats),
		ReadExternalCue:    cfg.ReadExternalCue,
		LossyCueMinMinutes: cfg.LossyCueMinMinutes,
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

	authMode := "LAN/VPN open (username required)"
	if cfg.Password != "" {
		authMode = fmt.Sprintf("Subsonic auth enabled (user=%s)", cfg.Username)
	}
	slog.Info("mini-subsonic server started",
		"listen", cfg.Listen,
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
	)

	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("http server exited with error", "err", err)
		os.Exit(1)
	}
}

func runScan(args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.toml (optional)")
	mediaRoot := fs.String("root", "", "Override media library root directory")
	dbPath := fs.String("db", "", "Override SQLite database path")
	logDir := fs.String("log-dir", "", "Override log directory path")
	embeddedCue := fs.String("embedded-cue-formats", "", "Comma-separated lossless formats to check for embedded CUE")
	readExtCue := fs.Bool("read-external-cue", false, "Look up external .cue for untagged lossless files without embedded CUE")
	lossyCueMin := fs.Int("lossy-cue-min-minutes", -1, "Split lossy mixes longer than X minutes using matching external .cue (0 disables)")
	forceFull := fs.Bool("full", false, "Force a full re-probe of all audio files even when library.db is non-empty")
	_ = fs.Parse(args)
	readExtCueSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "read-external-cue" {
			readExtCueSet = true
		}
	})

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	if *mediaRoot != "" {
		cfg.MediaRoot = *mediaRoot
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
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
	summary, err := scanner.FullScan(store, cfg.MediaRoot, scanner.ScanOptions{EmbeddedCueFormats: config.ParseEmbeddedCueFormats(cfg.EmbeddedCueFormats), ReadExternalCue: cfg.ReadExternalCue, LossyCueMinMinutes: cfg.LossyCueMinMinutes, ForceFull: *forceFull})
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
