package flac_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// TestLargeLeadingMetadata decodes CELLAR subset fixture 55, which has 78 MiB
// of metadata (see testdata/heavy/README.md). It skips when Git LFS has not
// fetched the file.
func TestLargeLeadingMetadata(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/heavy/flac/cellar-subset-55.flac")
	if os.IsNotExist(err) {
		t.Skip("fixture not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/")) {
		t.Skip("Git LFS pointer; run git lfs pull")
	}
	info := data[8:42]
	total := binary.BigEndian.Uint64(info[10:]) & (1<<36 - 1)
	for name, source := range map[string]io.Reader{
		"random":  bytes.NewReader(data),
		"forward": forwardOnly(data),
	} {
		t.Run(name, func(t *testing.T) {
			frames, sum := decodeSum(t.Context(), t, source)
			if frames != total {
				t.Errorf("frames = %d, want %d", frames, total)
			}
			if !bytes.Equal(sum, info[18:]) {
				t.Errorf("MD5 = %x, want %x", sum, info[18:])
			}
		})
	}
}

// decodeSum returns the frame count and the MD5 checksum of the samples, as
// STREAMINFO defines it.
func decodeSum(ctx context.Context, t *testing.T, source io.Reader) (uint64, []byte) {
	t.Helper()
	r, err := media.NewReader[int32](ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	format := r.PCMFormat()
	width := (format.Encoding.Bits + 7) / 8
	buf := make(audio.Buffer[int32], len(format.Layout))
	for ch := range buf {
		buf[ch] = make([]int32, 4096)
	}
	var frames uint64
	var raw []byte
	h := md5.New()
	for {
		n, err := r.ReadFrames(buf)
		raw = raw[:0]
		for i := range n {
			for _, plane := range buf {
				raw = append(raw, binary.LittleEndian.AppendUint32(nil, uint32(plane[i]))[:width]...)
			}
		}
		h.Write(raw)
		frames += uint64(n)
		if err == io.EOF {
			return frames, h.Sum(nil)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
