package dts_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"testing"
)

// heavyFixture reads a fixture from testdata/heavy, which Git LFS stores. The
// test skips when the file is missing or still an LFS pointer.
func heavyFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/heavy/dts/" + name)
	if os.IsNotExist(err) {
		t.Skipf("%s: not present", name)
	}
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/")) {
		t.Skipf("%s: Git LFS pointer; run git lfs pull", name)
	}
	return data
}

// pcmHash is the SHA-256 of interleaved little-endian int32 samples.
func pcmHash(pcm [][]int32) string {
	h := sha256.New()
	var b [4]byte
	for i := range frames(pcm) {
		for ch := range pcm {
			binary.LittleEndian.PutUint32(b[:], uint32(pcm[ch][i]))
			h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestRealWorldStreams decodes excerpts of real DTS-HD Master Audio and DTS
// Core streams (see testdata/heavy/README.md). The hashes are of this
// decoder's output in its own channel order. Written as WAVE, the lossless
// stream is byte-identical to ffmpeg's decode; the lossy Core stream agrees
// with ffmpeg to 90 dB per 512-frame block, except in near-silent blocks and
// where ffmpeg's float output exceeds full scale.
func TestRealWorldStreams(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channels int
		rate     int
		frames   int
		hash     string
	}{
		{"dtshd-ma-51-24-48000.dts", 6, 48000, 480256, "195fc50cba9972c33def9243eb652922f5ae8643002e96abf1b2fd2f1bf8a1f3"},
		{"dts-core-stereo-44100.dts", 2, 44100, 441856, "59a8461a245ee763b34c1b57450744d6dc88c0b346aef16ef634bb1883484877"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := heavyFixture(t, tc.name)
			got := decode[int32](t, data, false)
			if got.openErr != nil {
				t.Fatal(got.openErr)
			}
			if len(got.format.Layout) != tc.channels || got.format.RateHz != tc.rate {
				t.Fatalf("format = %d channels at %d Hz, want %d at %d", len(got.format.Layout), got.format.RateHz, tc.channels, tc.rate)
			}
			if n := frames(got.pcm); n != tc.frames {
				t.Fatalf("frames = %d, want %d", n, tc.frames)
			}
			if h := pcmHash(got.pcm); h != tc.hash {
				t.Fatalf("PCM hash = %s, want %s", h, tc.hash)
			}
		})
	}
}
