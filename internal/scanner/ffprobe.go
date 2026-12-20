package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type ffprobeOutput struct {
	Streams []ffprobeStream `json:"streams"`
	Format  ffprobeFormat   `json:"format"`
}

type ffprobeStream struct {
	Index       int               `json:"index"`
	CodecName   string            `json:"codec_name"`
	CodecType   string            `json:"codec_type"`
	SampleRate  string            `json:"sample_rate"`
	Channels    int               `json:"channels"`
	BitRate     string            `json:"bit_rate"`
	Duration    string            `json:"duration"`
	Disposition map[string]int    `json:"disposition"`
	Tags        map[string]string `json:"tags"`
}

type ffprobeFormat struct {
	Filename string            `json:"filename"`
	Duration string            `json:"duration"`
	Size     string            `json:"size"`
	BitRate  string            `json:"bit_rate"`
	Tags     map[string]string `json:"tags"`
}

type ProbeResult struct {
	Path           string
	Suffix         string
	AudioCodec     string
	ContentType    string
	DurationSec    float64
	SizeBytes      int64
	BitRateKbps    int
	SampleRate     int
	Channels       int
	HasAttachedPic bool
	Tags           map[string]string // lower-cased keys, merged from stream + format
}

var yearRe = regexp.MustCompile(`\b(19\d{2}|20\d{2}|21\d{2})\b`)

// probeTimeout bounds a single ffprobe call so a corrupt or stalled file cannot hang a scan.
const probeTimeout = 2 * time.Minute

func ProbeFile(ctx context.Context, path string) (*ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		"ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe %q failed: %w (%s)", path, err, strings.TrimSpace(stderr.String()))
	}

	var out ffprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("parse ffprobe json for %q: %w", path, err)
	}

	suffix := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	res := &ProbeResult{
		Path:        path,
		Suffix:      suffix,
		ContentType: contentTypeForSuffix(suffix),
		Tags:        make(map[string]string),
	}

	var audioStream *ffprobeStream
	for i := range out.Streams {
		s := &out.Streams[i]
		if s.CodecType == "audio" && audioStream == nil {
			audioStream = s
		}
		if s.Disposition["attached_pic"] == 1 {
			res.HasAttachedPic = true
		} else if s.CodecType == "video" {
			switch strings.ToLower(s.CodecName) {
			case "mjpeg", "png", "bmp", "webp", "gif":
				res.HasAttachedPic = true
			}
		}
	}

	// Merge tags case-insensitively: audio stream tags first (crucial for .opus/ogg), then format tags.
	if audioStream != nil {
		res.AudioCodec = strings.ToLower(audioStream.CodecName)
		for k, v := range audioStream.Tags {
			if strings.TrimSpace(v) != "" {
				res.Tags[strings.ToLower(k)] = v
			}
		}
		if sr, err := strconv.Atoi(audioStream.SampleRate); err == nil {
			res.SampleRate = sr
		}
		res.Channels = audioStream.Channels
	}
	for k, v := range out.Format.Tags {
		if strings.TrimSpace(v) != "" {
			res.Tags[strings.ToLower(k)] = v
		}
	}

	if d, err := strconv.ParseFloat(out.Format.Duration, 64); err == nil && d > 0 {
		res.DurationSec = d
	} else if audioStream != nil {
		if d, err := strconv.ParseFloat(audioStream.Duration, 64); err == nil && d > 0 {
			res.DurationSec = d
		}
	}

	if sz, err := strconv.ParseInt(out.Format.Size, 10, 64); err == nil {
		res.SizeBytes = sz
	}

	// Bitrate in kbps: prefer audio stream bit_rate, fallback to format bit_rate.
	var brBps float64
	if audioStream != nil && audioStream.BitRate != "" {
		brBps, _ = strconv.ParseFloat(audioStream.BitRate, 64)
	}
	if brBps <= 0 && out.Format.BitRate != "" {
		brBps, _ = strconv.ParseFloat(out.Format.BitRate, 64)
	}
	if brBps > 0 {
		res.BitRateKbps = int(math.Round(brBps / 1000.0))
	}

	applyID3v1Fallback(path, res)
	applyLatin1CJKFallback(res)
	return res, nil
}

func contentTypeForSuffix(suffix string) string {
	switch suffix {
	case "mp3":
		return "audio/mpeg"
	case "m4a":
		return "audio/mp4"
	case "aac":
		return "audio/aac"
	case "opus":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	case "tak":
		return "audio/x-tak"
	case "wv":
		return "audio/x-wavpack"
	case "ape":
		return "audio/x-ape"
	case "tta":
		return "audio/x-tta"
	case "mpc":
		return "audio/x-musepack"
	default:
		return "application/octet-stream"
	}
}

func (p *ProbeResult) Tag(keys ...string) string {
	for _, k := range keys {
		if v, ok := p.Tags[strings.ToLower(k)]; ok {
			v = strings.TrimSpace(v)
			if v != "" {
				return v
			}
		}
	}
	return ""
}

func parseSlashInt(s string, fallback int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	if left, _, ok := strings.Cut(s, "/"); ok {
		s = strings.TrimSpace(left)
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}

func parseYear(s string) int {
	m := yearRe.FindString(s)
	if m == "" {
		return 0
	}
	y, _ := strconv.Atoi(m)
	return y
}
