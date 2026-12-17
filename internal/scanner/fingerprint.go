package scanner

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
)

const fpSampleBytes = 64 * 1024 // 64KB per sample window (max 192KB total I/O per file)

// ComputeFileFingerprint computes a fast, path-independent content fingerprint from
// file size + head 64KB + middle 64KB + tail 64KB (128-bit hex SHA-256 prefix).
func ComputeFileFingerprint(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return ""
	}
	size := st.Size()

	h := sha256.New()
	var sizeBuf [8]byte
	binary.BigEndian.PutUint64(sizeBuf[:], uint64(size))
	_, _ = h.Write(sizeBuf[:])

	buf := make([]byte, fpSampleBytes)
	readAt := func(off int64) {
		if off < 0 {
			off = 0
		}
		if off >= size && size > 0 {
			return
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return
		}
		n, _ := io.ReadFull(f, buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
	}

	if size <= int64(fpSampleBytes)*3 {
		// Small file: hash entire content directly.
		_, _ = io.Copy(h, f)
	} else {
		readAt(0)
		readAt(size/2 - int64(fpSampleBytes)/2)
		readAt(size - int64(fpSampleBytes))
	}

	return hex.EncodeToString(h.Sum(nil)[:16])
}

// ComputeTrackFingerprint derives a unique track fingerprint:
// - Normal tracks use the audio file's content fingerprint directly.
// - CUE-split tracks combine the container file fingerprint with cue_index and rounded start/duration.
func ComputeTrackFingerprint(fileFP string, isCue bool, cueIndex int, startSec, durationSec float64) string {
	if fileFP == "" {
		return ""
	}
	if !isCue {
		return fileFP
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|cue|%d|%d|%d",
		fileFP, cueIndex, int64(math.Round(startSec)), int64(math.Round(durationSec)))))
	return hex.EncodeToString(sum[:16])
}
