package subsonic

import (
	"context"
	"os"
	"sync"

	"mini-subsonic/internal/scanner"
)

const probeCacheMaxEntries = 256

type probeCacheKey struct {
	path  string
	mtime int64
	size  int64
}

type probeCacheEntry struct {
	res *scanner.ProbeResult
	seq uint64
}

type probeCache struct {
	mu      sync.Mutex
	entries map[probeCacheKey]probeCacheEntry
	seq     uint64
}

func newProbeCache() *probeCache {
	return &probeCache{
		entries: make(map[probeCacheKey]probeCacheEntry),
	}
}

func (pc *probeCache) ProbeFile(ctx context.Context, path string) (*scanner.ProbeResult, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	key := probeCacheKey{
		path:  path,
		mtime: st.ModTime().UnixNano(),
		size:  st.Size(),
	}
	pc.mu.Lock()
	if e, ok := pc.entries[key]; ok {
		pc.seq++
		e.seq = pc.seq
		pc.entries[key] = e
		pc.mu.Unlock()
		return e.res, nil
	}
	pc.mu.Unlock()

	res, err := scanner.ProbeFile(ctx, path)
	if err != nil || res == nil {
		return res, err
	}

	pc.mu.Lock()
	defer pc.mu.Unlock()
	if len(pc.entries) >= probeCacheMaxEntries {
		var oldestKey probeCacheKey
		var oldestSeq uint64
		first := true
		for k, v := range pc.entries {
			if first || v.seq < oldestSeq {
				oldestKey = k
				oldestSeq = v.seq
				first = false
			}
		}
		if !first {
			delete(pc.entries, oldestKey)
		}
	}
	pc.seq++
	pc.entries[key] = probeCacheEntry{res: res, seq: pc.seq}
	return res, nil
}
