package subsonic

import (
	"context"
	"fmt"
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
	done chan struct{}
	res  *scanner.ProbeResult
	err  error
}

type probeCache struct {
	mu      sync.Mutex
	entries map[probeCacheKey]probeCacheEntry
	flights map[probeCacheKey]*probeFlightCall
	seq     uint64
	probeFn func(context.Context, string) (*scanner.ProbeResult, error)
}

func newProbeCache() *probeCache {
	return &probeCache{
		entries: make(map[probeCacheKey]probeCacheEntry),
		flights: make(map[probeCacheKey]*probeFlightCall),
		probeFn: scanner.ProbeFile,
	}
}

func cloneProbeResult(src *scanner.ProbeResult) *scanner.ProbeResult {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Tags != nil {
		cp.Tags = make(map[string]string, len(src.Tags))
		for k, v := range src.Tags {
			cp.Tags[k] = v
		}
	}
	return &cp
}

func (pc *probeCache) ProbeFile(ctx context.Context, path string) (out *scanner.ProbeResult, retErr error) {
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
		res := cloneProbeResult(e.res)
		pc.mu.Unlock()
		return res, nil
	}
	if fc, ok := pc.flights[key]; ok {
		pc.mu.Unlock()
		select {
		case <-fc.done:
			return cloneProbeResult(fc.res), fc.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fc := &probeFlightCall{done: make(chan struct{})}
	pc.flights[key] = fc
	probeFn := pc.probeFn
	if probeFn == nil {
		probeFn = scanner.ProbeFile
	}
	pc.mu.Unlock()

	defer func() {
		if r := recover(); r != nil {
			fc.res = nil
			fc.err = fmt.Errorf("probe panic: %v", r)
			out = nil
			retErr = fc.err
		}
		pc.mu.Lock()
		delete(pc.flights, key)
		pc.mu.Unlock()
		close(fc.done)
	}()

	res, err := probeFn(context.WithoutCancel(ctx), path)
	fc.res = res
	fc.err = err
	if err != nil || res == nil {
		return cloneProbeResult(res), err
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
	pc.entries[key] = probeCacheEntry{res: cloneProbeResult(res), seq: pc.seq}
	pc.mu.Unlock()
	return cloneProbeResult(res), nil
}
