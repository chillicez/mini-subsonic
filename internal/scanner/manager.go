package scanner

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"mini-subsonic/internal/db"
)

type Status struct {
	Scanning bool
	Count    int
	LastScan time.Time
}

type Manager struct {
	store     *db.Store
	mediaRoot string
	opts      ScanOptions

	mu       sync.Mutex
	scanning bool
	count    int
	lastScan time.Time
}

func NewManager(store *db.Store, mediaRoot string, opts ScanOptions) *Manager {
	m := &Manager{
		store:     store,
		mediaRoot: mediaRoot,
		opts:      opts,
	}
	if n, err := store.TotalSongCount(); err == nil {
		m.count = n
	}
	return m
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	st := Status{
		Scanning: m.scanning,
		Count:    m.count,
		LastScan: m.lastScan,
	}
	m.mu.Unlock()
	if st.Scanning {
		if n, err := m.store.TotalSongCount(); err == nil {
			st.Count = n
		}
	}
	return st
}

// TriggerAsync starts a non-overlapping background full scan if one is not already running.
// Returns true if a new scan was started, false if a scan was already in progress.
func (m *Manager) TriggerAsync(trigger string) bool {
	m.mu.Lock()
	if m.scanning {
		m.mu.Unlock()
		slog.Info("scan trigger skipped (already running)", "trigger", trigger)
		return false
	}
	m.scanning = true
	m.mu.Unlock()

	slog.Info("scan triggered", "trigger", trigger, "media_root", m.mediaRoot)

	go func() {
		start := time.Now()
		summary, err := FullScan(m.store, m.mediaRoot, m.opts)
		elapsed := time.Since(start).Round(time.Millisecond)

		m.mu.Lock()
		defer m.mu.Unlock()
		m.scanning = false
		if err != nil {
			slog.Error("background scan failed", "trigger", trigger, "elapsed", elapsed.String(), "err", err)
			return
		}
		m.count = summary.TotalSongs
		m.lastScan = time.Now().UTC()
		slog.Info("background scan finished",
			"trigger", trigger,
			"mode", summary.Mode,
			"elapsed", elapsed.String(),
			"scanned_files", summary.ScannedFiles,
			"skipped_files", summary.SkippedFiles,
			"failed_files", summary.FailedFiles,
			"albums", summary.TotalAlbums,
			"total_songs", summary.TotalSongs,
			"pruned_songs", summary.DeletedSongs,
		)
	}()

	return true
}

// StartPeriodic launches a background ticker that triggers a scan every interval until ctx is canceled.
// If interval <= 0, periodic scanning is disabled.
func (m *Manager) StartPeriodic(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		slog.Info("periodic auto-scan disabled")
		return
	}
	slog.Info("periodic auto-scan scheduled", "interval", interval.String())
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.TriggerAsync("periodic")
			}
		}
	}()
}
