package mp3_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The golden records of internal/test/golden hold what the repository's
// decoder and encoder produced. These tests check that the new path produces
// the same frame counts, samples and bytes.

func goldenRecord(t *testing.T, rel string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "test", "golden", "testdata", "golden", rel))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, " = "); ok {
			out[k] = v
		}
	}
	return out
}

func TestFixturesMatchGoldenRecords(t *testing.T) {
	for _, name := range []string{"mp3-left-44100.mp3", "mp3-gapless-mono-44100.mp3"} {
		t.Run(name, func(t *testing.T) {
			rec := goldenRecord(t, "fixtures/testdata__"+name+".txt")
			data := repoFile(t, "testdata/"+name)
			r, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			pcm, end := drain(r, len(r.PCMFormat().Layout))
			if endClass(end) != "eof" {
				t.Fatal(end)
			}
			if got := fmt.Sprint(len(pcm[0])); got != rec["decode.frames"] {
				t.Errorf("frames %s, golden %s", got, rec["decode.frames"])
			}
			var raw []byte
			for i := range pcm[0] {
				for ch := range pcm {
					raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(pcm[ch][i]))
				}
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != rec["decode.sha256"] {
				t.Errorf("sha256 %s, golden %s", got, rec["decode.sha256"])
			}
		})
	}
}

// goldenSignal is the signal of the golden encoder tests as float32.
func goldenSignal(channels, frames int) audio.Buffer[float32] {
	out := make(audio.Buffer[float32], channels)
	state := uint32(0x5d024ba2)
	for ch := range out {
		out[ch] = make([]float32, frames)
	}
	for i := range frames {
		for ch := range out {
			period := int64(97 + 46*ch)
			wave := (int64(i) % period) << 31 / period
			if wave > 1<<30 {
				wave = 1<<31 - wave
			}
			wave -= 1 << 29
			state = state*1664525 + 1013904223
			out[ch][i] = float32(float64(int32(wave+int64(int32(state)>>8))) / (1 << 31))
		}
	}
	for i, v := range []int32{1<<31 - 1, -1 << 31, 0, -1, 1} {
		if i < frames {
			for ch := range out {
				out[ch][i] = float32(float64(v) / (1 << 31))
			}
		}
	}
	return out
}

func TestEncoderMatchesGoldenRecords(t *testing.T) {
	rec := goldenRecord(t, "encoders/mp3.txt")
	type tc struct {
		key               string
		rate, channels, n int
		declared, forward bool
		prefix            int
	}
	cases := []tc{
		{"matrix.f32.2ch.48000", 48000, 2, 1024, true, false, 0},
		{"matrix.f32.2ch.44100", 44100, 2, 1024, true, false, 0},
		{"matrix.f32.1ch.48000", 48000, 1, 1024, true, false, 0},
		{"matrix.f32.1ch.44100", 44100, 1, 1024, true, false, 0},
		{"case.known-count", 48000, 2, 9001, true, false, 0},
		{"case.unknown-count", 48000, 2, 9001, false, false, 0},
		{"case.forward", 48000, 2, 9001, true, true, 0},
		{"case.offset-output", 48000, 2, 9001, true, false, 37},
		{"case.one-frame", 48000, 2, 1, true, false, 0},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			var dst memFile
			dst.buf = bytes.Repeat([]byte{0xa5}, c.prefix)
			dst.pos = int64(c.prefix)
			var fwd bytes.Buffer
			var w interface {
				Write([]byte) (int, error)
			} = &dst
			if c.forward {
				w = &fwd
			}
			var opts []media.WriterOption
			if c.declared {
				opts = append(opts, media.WithFrameCount(int64(c.n)))
			}
			pcm := goldenSignal(c.channels, c.n)
			if err := newEncode(t, w, 192, floatFormat(c.rate, c.channels), pcm, opts...); err != nil {
				t.Fatal(err)
			}
			out := dst.buf
			if c.forward {
				out = fwd.Bytes()
			}
			want := fmt.Sprintf("bytes=%d sha256=%x", len(out), sha256.Sum256(out))
			if !strings.HasSuffix(rec[c.key], want) {
				t.Errorf("%s: got %s, golden %s", c.key, want, rec[c.key])
			}
		})
	}
}
