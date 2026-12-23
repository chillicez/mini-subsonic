package scanner

import (
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var coverImageExts = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".webp": true,
	".gif":  true,
	".bmp":  true,
}

// FindExternalCover looks for case-insensitive cover.* or folder.* images in dirPath.
// Priority: cover.* before folder.*.
func FindExternalCover(dirPath string) (string, bool) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return "", false
	}
	return findExternalCoverInEntries(dirPath, entries)
}

func findExternalCoverInEntries(dirPath string, entries []os.DirEntry) (string, bool) {

	type candidate struct {
		priority int
		lower    string
		fullPath string
	}
	var cands []candidate
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if !coverImageExts[ext] {
			continue
		}
		base := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		switch base {
		case "cover":
			cands = append(cands, candidate{priority: 1, lower: strings.ToLower(name), fullPath: filepath.Join(dirPath, name)})
		case "folder":
			cands = append(cands, candidate{priority: 2, lower: strings.ToLower(name), fullPath: filepath.Join(dirPath, name)})
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].priority != cands[j].priority {
			return cands[i].priority < cands[j].priority
		}
		return cands[i].lower < cands[j].lower
	})
	return cands[0].fullPath, true
}

// ComputeCoverHash returns a stable 16-char hex fingerprint derived from the cover source's
// path, mtime, and size — independent of auto-increment album IDs.
func ComputeCoverHash(coverPath string) string {
	if coverPath == "" {
		return ""
	}
	st, err := os.Stat(coverPath)
	if err != nil {
		return ""
	}
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%d", coverPath, st.ModTime().UnixNano(), st.Size())))
	return fmt.Sprintf("%x", sum[:8])
}
