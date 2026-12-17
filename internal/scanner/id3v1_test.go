package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestApplyID3v1FallbackGBK(t *testing.T) {
	tmp := t.TempDir()
	mp3Path := filepath.Join(tmp, "01_test.mp3")

	enc := simplifiedchinese.GB18030.NewEncoder()
	titleGBK, _ := enc.Bytes([]byte("江河水"))
	artistGBK, _ := enc.Bytes([]byte("闵慧芬 李炜"))
	albumGBK, _ := enc.Bytes([]byte("江河水"))

	var tag [128]byte
	copy(tag[0:3], "TAG")
	copy(tag[3:33], titleGBK)
	copy(tag[33:63], artistGBK)
	copy(tag[63:93], albumGBK)
	copy(tag[97:125], "SACD")
	tag[125] = 0
	tag[126] = 1

	payload := append([]byte{0xff, 0xfb, 0xe0, 0x44, 0x00, 0x00}, tag[:]...)
	if err := os.WriteFile(mp3Path, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	res := &ProbeResult{
		Suffix: "mp3",
		Tags: map[string]string{
			"title":   "����ˮ",
			"artist":  "�ɻ۷� ����",
			"album":   "����ˮ",
			"comment": "SACD",
		},
	}
	applyID3v1Fallback(mp3Path, res)

	if res.Tags["title"] != "江河水" {
		t.Errorf("expected title=江河水, got %q", res.Tags["title"])
	}
	if res.Tags["artist"] != "闵慧芬 李炜" {
		t.Errorf("expected artist=闵慧芬 李炜, got %q", res.Tags["artist"])
	}
	if res.Tags["album"] != "江河水" {
		t.Errorf("expected album=江河水, got %q", res.Tags["album"])
	}
}
