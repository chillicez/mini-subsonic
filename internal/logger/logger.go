package logger

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type dailyFileWriter struct {
	mu      sync.Mutex
	dir     string
	curDate string
	file    *os.File
}

func newDailyFileWriter(dir string) (*dailyFileWriter, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log dir %q: %w", dir, err)
	}
	w := &dailyFileWriter{dir: dir}
	if err := w.rotateLocked(time.Now().Format("2006-01-02")); err != nil {
		return nil, err
	}
	return w, nil
}

const logRetentionDays = 7

func (w *dailyFileWriter) rotateLocked(dateStr string) error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	p := filepath.Join(w.dir, fmt.Sprintf("mini-subsonic-%s.log", dateStr))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log file %q: %w", p, err)
	}
	w.file = f
	w.curDate = dateStr
	w.pruneOldLogsLocked(time.Now())
	return nil
}

// pruneOldLogsLocked removes mini-subsonic-YYYY-MM-DD.log files older than 7 days.
func (w *dailyFileWriter) pruneOldLogsLocked(now time.Time) {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -logRetentionDays).Format("2006-01-02")
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "mini-subsonic-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		datePart := strings.TrimSuffix(strings.TrimPrefix(name, "mini-subsonic-"), ".log")
		if len(datePart) != len("2006-01-02") {
			continue
		}
		if _, err := time.Parse("2006-01-02", datePart); err != nil {
			continue
		}
		if datePart < cutoff {
			_ = os.Remove(filepath.Join(w.dir, name))
		}
	}
}

func (w *dailyFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	today := time.Now().Format("2006-01-02")
	if w.file == nil || w.curDate != today {
		if err := w.rotateLocked(today); err != nil {
			return 0, err
		}
	}
	return w.file.Write(p)
}

func (w *dailyFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}

func (w *dailyFileWriter) CurrentPath() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return filepath.Join(w.dir, fmt.Sprintf("mini-subsonic-%s.log", w.curDate))
}

var levelVar slog.LevelVar

// SetLevel updates the active log level dynamically at runtime.
func SetLevel(levelStr string) slog.Level {
	lvl := parseLevel(levelStr)
	levelVar.Set(lvl)
	return lvl
}

// Init configures the global slog default logger writing structured text logs to both
// stdout and a daily log file inside logDir (if logDir is non-empty).
// Returns a cleanup function to close the log file and the active log file path.
func Init(logDir, levelStr string) (cleanup func(), logFilePath string, err error) {
	SetLevel(levelStr)
	opts := &slog.HandlerOptions{Level: &levelVar}

	var writer io.Writer = os.Stdout
	var fw *dailyFileWriter
	if strings.TrimSpace(logDir) != "" {
		fw, err = newDailyFileWriter(logDir)
		if err != nil {
			return func() {}, "", err
		}
		writer = io.MultiWriter(os.Stdout, fw)
		logFilePath = fw.CurrentPath()
	}

	handler := slog.NewTextHandler(writer, opts)
	slog.SetDefault(slog.New(handler))

	cleanup = func() {
		if fw != nil {
			_ = fw.Close()
		}
	}
	return cleanup, logFilePath, nil
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
