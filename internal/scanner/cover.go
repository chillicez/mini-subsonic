package scanner

import (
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
