package subsonic

import (
	"context"
	"os"
	"sync"

	"mini-subsonic/internal/scanner"
)

const probeCacheMaxEntries = 1024

type probeCacheKey struct {
	path  string
	mtime int64
	size  int64
}

type probeCacheEntry struct {
	res *scanner.ProbeResult
	seq uint64
}

type probeFlightCall struct {
	wg  sync.WaitGroup
	res *scanner.ProbeResult
	err error
}

type probeCache struct {
	mu      sync.Mutex
	entries map[probeCacheKey]probeCacheEntry
	flights map[probeCacheKey]*probeFlightCall
	seq     uint64
}

func newProbeCache() *probeCache {
	return &probeCache{
		entries: make(map[probeCacheKey]probeCacheEntry),
		flights: make(map[probeCacheKey]*probeFlightCall),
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
	if fc, ok := pc.flights[key]; ok {
		pc.mu.Unlock()
		fc.wg.Wait()
		return fc.res, fc.err
	}
	fc := &probeFlightCall{}
	fc.wg.Add(1)
	pc.flights[key] = fc
	pc.mu.Unlock()

	defer func() {
		pc.mu.Lock()
		delete(pc.flights, key)
		pc.mu.Unlock()
		fc.wg.Done()
	}()

	res, err := scanner.ProbeFile(context.WithoutCancel(ctx), path)
	fc.res = res
	fc.err = err
	if err != nil || res == nil {
		return res, err
	}

	pc.mu.Lock()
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
	pc.mu.Unlock()
	return res, nil
}
