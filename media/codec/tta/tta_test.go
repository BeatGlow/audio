package tta_test

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/tta"
)

const fixtureDir = "../../../testdata/tta/"

// fixture is a TTA file split into its header and frames.
type fixture struct {
	name   string
	header tta.Header
	config []byte
	frames [][]byte // With their CRCs.
	want   string   // SHA-256 of the PCM from FFmpeg's decoder.
}

func fixtureNames(t testing.TB) map[string]string {
	t.Helper()
	f, err := os.Open(fixtureDir + "pcm.sha256")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sums := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) == 2 {
			sums[strings.TrimSuffix(fields[1], ".pcm")] = fields[0]
		}
	}
	return sums
}

func loadFixtures(t testing.TB) []fixture {
	t.Helper()
	var out []fixture
	for name, want := range fixtureNames(t) {
		data, err := os.ReadFile(filepath.Join(fixtureDir, name+".tta"))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, split(t, name, data, want))
	}
	return out
}

func split(t testing.TB, name string, data []byte, want string) fixture {
	t.Helper()
	h, err := tta.ParseHeader(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	full := h.FrameSamples()
	n := (int(h.Samples) + full - 1) / full
	pos := tta.HeaderSize + 4*n + 4
	f := fixture{name: name, header: h, config: data[:tta.HeaderSize], want: want}
	for i := range n {
		size := int(binary.LittleEndian.Uint32(data[tta.HeaderSize+4*i:]))
		f.frames = append(f.frames, data[pos:pos+size])
		pos += size
	}
	return f
}

func TestDecodeFFmpegFixtures(t *testing.T) {
	for _, f := range loadFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			dec, err := tta.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: tta.ID, Config: f.config})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dec.Close() }()
			sum := sha256.New()
			var pts int64
			full := int64(f.header.FrameSamples())
			for _, frame := range f.frames {
				err := dec.Decode(media.Packet{Data: frame, PTS: pts, Duration: media.NoTime}, func(b audio.Block) error {
					buf := b.(audio.Buffer[int32])
					sum.Write(pack(buf, f.header.Bits))
					return nil
				})
				if err != nil {
					t.Fatalf("frame at %d: %v", pts, err)
				}
				pts += full
			}
			if got := hex.EncodeToString(sum.Sum(nil)); got != f.want {
				t.Errorf("PCM hash %s, want %s", got, f.want)
			}
		})
	}
}

// pack interleaves a buffer as FFmpeg's raw PCM: unsigned 8-bit, or
// little-endian 16- and 24-bit.
func pack(b audio.Buffer[int32], bits int) []byte {
	width := bits / 8
	out := make([]byte, 0, b.Frames()*len(b)*width)
	for i := range b.Frames() {
		for c := range b {
			v := b[c][i]
			switch bits {
			case 8:
				out = append(out, byte(v+128))
			case 16:
				out = append(out, byte(v), byte(v>>8))
			default:
				out = append(out, byte(v), byte(v>>8), byte(v>>16))
			}
		}
	}
	return out
}

// decodeAll returns the planes of a fixture.
func decodeAll(t testing.TB, f fixture) audio.Buffer[int32] {
	t.Helper()
	dec, err := tta.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: tta.ID, Config: f.config})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dec.Close() }()
	out := make(audio.Buffer[int32], f.header.Channels)
	var pts int64
	for _, frame := range f.frames {
		err := dec.Decode(media.Packet{Data: frame, PTS: pts, Duration: media.NoTime}, func(b audio.Block) error {
			for c, plane := range b.(audio.Buffer[int32]) {
				out[c] = append(out[c], plane...)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		pts += int64(f.header.FrameSamples())
	}
	return out
}

func TestEncodeMatchesFFmpeg(t *testing.T) {
	for _, f := range loadFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			pcm := decodeAll(t, f)
			format := audio.Format{
				RateHz:   f.header.Rate,
				Layout:   tta.Layout(f.header.Channels),
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: f.header.Bits},
			}
			enc, err := tta.Codec{}.NewEncoder(t.Context(), format, media.EncodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var got [][]byte
			emit := func(p media.Packet) error {
				got = append(got, append([]byte(nil), p.Data...))
				return nil
			}
			// Feed odd-sized blocks to cross frame boundaries.
			const step = 1237
			for at := 0; at < pcm.Frames(); at += step {
				end := min(at+step, pcm.Frames())
				block := make(audio.Buffer[int32], len(pcm))
				for c := range block {
					block[c] = pcm[c][at:end]
				}
				if err := enc.Encode(block, emit); err != nil {
					t.Fatal(err)
				}
			}
			if err := enc.Flush(emit); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(f.frames) {
				t.Fatalf("%d frames, want %d", len(got), len(f.frames))
			}
			for i := range got {
				if string(got[i]) != string(f.frames[i]) {
					t.Fatalf("frame %d differs from FFmpeg's (%d and %d bytes)", i, len(got[i]), len(f.frames[i]))
				}
			}
			s := enc.Stream()
			if string(s.Config) != string(f.config) || s.Frames != int64(f.header.Samples) {
				t.Errorf("final stream: config %x frames %d", s.Config, s.Frames)
			}
		})
	}
}
