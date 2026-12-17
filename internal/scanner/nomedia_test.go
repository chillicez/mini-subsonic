package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"mini-subsonic/internal/db"
)

func TestScanSkipsNomediaDirAndSubdirs(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	musicRoot := filepath.Join(tmp, "music")
	exclDir := filepath.Join(musicRoot, "private")
	exclSub := filepath.Join(exclDir, "nested")
	inclDir := filepath.Join(musicRoot, "public")
	for _, d := range []string{exclSub, inclDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(exclDir, ".nomedia"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exclDir, "secret.mp3"), []byte("not-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exclSub, "deep.flac"), []byte("not-audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := FullScan(store, musicRoot, ScanOptions{})
	if err != nil {
		t.Fatalf("FullScan failed: %v", err)
	}
	if res.ScannedFiles != 0 || res.FailedFiles != 0 || res.TotalSongs != 0 {
		t.Fatalf("expected 0 scanned/failed/total under .nomedia, got %+v", res)
	}
}
