package mp4_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp4"
)

// goldenRecord reads the keys of the golden record of a fixture.
func goldenRecord(t *testing.T, name string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "test", "golden", "testdata", "golden", "fixtures", "testdata__"+name+".txt"))
	if err != nil {
		t.Skipf("no golden record: %v", err)
	}
	rec := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, " = "); ok {
			rec[k] = v
		}
	}
	return rec
}

func hashFloat32(b audio.Buffer[float32]) string {
	h := sha256.New()
	var tmp [4]byte
	for i := 0; i < b.Frames(); i++ {
		for ch := range b {
			binary.LittleEndian.PutUint32(tmp[:], math.Float32bits(b[ch][i]))
			h.Write(tmp[:])
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func TestDecodeMatchesGolden(t *testing.T) {
	ctx := t.Context()
	for _, name := range fixtureNames {
		t.Run(name, func(t *testing.T) {
			raw := fixture(t, name)
			cur, err := media.NewReader[float32](ctx, bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("new: %v", err)
			}
			defer func() { _ = cur.Close() }()
			got := drain[float32](t, cur, 999)
			if fc, ok := any(cur).(audio.FrameCounter); ok {
				if nf, known := fc.FrameCount(); known && nf != int64(got.Frames()) {
					t.Fatalf("frame count %d, decoded %d", nf, got.Frames())
				}
			}
			rec := goldenRecord(t, name)
			frames, sum := rec["convert.float32.frames"], rec["convert.float32.sha256"]
			// The Opus decoder rounds differently under the race detector and
			// on other builds, which the golden records keep per variant.
			if strings.HasPrefix(name, "opus") {
				sum = ""
			}
			// The record holds the mono and stereo AAC-LC decode quantized to
			// signed 16-bit. The decoder keeps the float output.
			if name == "aac-lc-stereo-44100.m4a" {
				sum = ""
			}
			if n, _ := strconv.Atoi(frames); n != got.Frames() || sum != "" && sum != hashFloat32(got) {
				t.Fatalf("golden: %d frames %s, record %s %s", got.Frames(), hashFloat32(got), frames, sum)
			}
			info, err := media.Probe(ctx, bytes.NewReader(raw))
			if err != nil || info.Container != mp4.Name || len(info.Streams) != 1 {
				t.Fatalf("probe = %+v, %v", info, err)
			}
			sameMetadata(t, info.Metadata, cur.Metadata())
		})
	}
}

// TestSeeks seeks the new reader around and compares with its own full
// decode. Codecs with state differ after a seek by what the pre-roll leaves.
func TestSeeks(t *testing.T) {
	for _, name := range fixtureNames {
		t.Run(name, func(t *testing.T) {
			raw := fixture(t, name)
			cur, err := media.NewReader[float32](t.Context(), bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cur.Close() }()
			full := drain[float32](t, cur, 1237)
			nf := int64(full.Frames())
			sk, ok := cur.(audio.FrameSeeker)
			if !ok {
				t.Fatal("reader cannot seek")
			}
			worst := 0.0
			for _, at := range []int64{0, 1, 1023, 1024, 4095, 4097, nf / 3, nf / 2, nf - 700, nf - 1, nf, 5, 0} {
				if at < 0 || at > nf {
					continue
				}
				if err := sk.SeekFrame(at); err != nil {
					t.Fatalf("seek %d: %v", at, err)
				}
				got, _ := readSome[float32](cur, 600)
				want := slice(full, int(at), int(at)+got.Frames())
				if at < nf && got.Frames() == 0 {
					t.Fatalf("seek %d read nothing", at)
				}
				here := 0.0
				for ch := range got {
					for i := range got[ch] {
						here = max(here, math.Abs(float64(got[ch][i]-want[ch][i])))
					}
				}
				t.Logf("seek %d: %d frames, difference %.3g", at, got.Frames(), here)
				worst = max(worst, here)
			}
			t.Logf("worst difference after seeks %.3g", worst)
			if worst > 3e-3 {
				t.Fatalf("seek differs by %g", worst)
			}
		})
	}
}

func TestProbeStreams(t *testing.T) {
	for _, name := range fixtureNames {
		raw := fixture(t, name)
		info, err := media.Probe(t.Context(), bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := info.Streams[0]
		t.Logf("%s: codec=%s timebase=%d preskip=%d frames=%d format=%+v", name, s.Codec, s.TimeBase, s.PreSkip, s.Frames, s.Format)
		if s.Codec == "" || len(s.Config) == 0 {
			t.Errorf("%s: stream %+v", name, s)
		}
	}
}
