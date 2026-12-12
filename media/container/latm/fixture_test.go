package latm_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/aac"
	"github.com/BeatGlow/audio/media/container/latm"
)

// The fixtures come from ffmpeg, used as a black box:
//
//	ffmpeg -f lavfi -i sine=frequency=1000:sample_rate=R:duration=1 -c:a aac \
//	    -b:a B -ac C -f latm [-smc-interval 1] out.loas
//
// and the same command with -f adts for the .adts reference. The expected
// packet counts and AudioSpecificConfig bytes are what `ffprobe
// -show_packets` and `ffprobe -show_streams -show_data` print for the .loas
// files (extradata 1188 and 1210).
var fixtures = []struct {
	loas, adts string
	rate, ch   int
	packets    int
	asc        []byte
}{
	{"sine-48k-mono.loas", "sine-48k-mono.adts", 48000, 1, 48, []byte{0x11, 0x88}},
	{"sine-44k-stereo.loas", "sine-44k-stereo.adts", 44100, 2, 45, []byte{0x12, 0x10}},
	// -smc-interval 1 repeats the StreamMuxConfig in every frame.
	{"sine-44k-stereo-smc1.loas", "sine-44k-stereo.adts", 44100, 2, 45, []byte{0x12, 0x10}},
}

func read(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// adtsPayloads splits an ADTS stream into its access units.
func adtsPayloads(t testing.TB, data []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) > 0 {
		h, err := mpeg4audio.ParseADTS(data)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, data[h.PayloadOffset():h.FrameLength])
		data = data[h.FrameLength:]
	}
	return out
}

func TestDecoderAgainstFFmpeg(t *testing.T) {
	for _, f := range fixtures {
		t.Run(f.loas, func(t *testing.T) {
			want := adtsPayloads(t, read(t, f.adts))
			data := read(t, f.loas)
			// Whole, and in chunks that split every header.
			for _, chunk := range []int{len(data), 1, 7, 1000} {
				d := latm.NewDecoder()
				var got [][]byte
				for rest := data; len(rest) > 0; {
					n := min(chunk, len(rest))
					d.Feed(rest[:n])
					rest = rest[n:]
					for {
						au, err := d.Next()
						if err != nil {
							t.Fatalf("chunk %d: %v", chunk, err)
						}
						if au == nil {
							break
						}
						got = append(got, au)
					}
				}
				if len(got) != f.packets {
					t.Fatalf("chunk %d: %d access units, ffprobe reports %d packets", chunk, len(got), f.packets)
				}
				for i := range got {
					if !bytes.Equal(got[i], want[i]) {
						t.Fatalf("chunk %d: access unit %d differs from the ADTS payload", chunk, i)
					}
				}
				if !bytes.Equal(d.Config(), f.asc) {
					t.Fatalf("config %x, ffprobe reports %x", d.Config(), f.asc)
				}
				if !d.ConfigChanged() || d.ConfigChanged() {
					t.Fatal("ConfigChanged must report the first config once")
				}
			}
		})
	}
}

func TestJoinMidStream(t *testing.T) {
	// The default file repeats the StreamMuxConfig every 20 frames, so a cut
	// head leaves elements that reuse a config the decoder never saw.
	data := read(t, "sine-44k-stereo.loas")
	d := latm.NewDecoder()
	d.Feed(data[300:5000]) // Past the first frame, which holds the config, and before the next one, at frame 20.
	n := 0
	for {
		au, err := d.Next()
		if err != nil {
			t.Fatal(err)
		}
		if au == nil {
			break
		}
		n++
	}
	if n != 0 || d.Config() != nil {
		t.Fatalf("%d access units and config %x without a StreamMuxConfig", n, d.Config())
	}
}

func demux(t testing.TB, data []byte) (media.Demuxer, error) {
	return latm.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{})
}

func TestDemuxer(t *testing.T) {
	for _, f := range fixtures {
		t.Run(f.loas, func(t *testing.T) {
			data := read(t, f.loas)
			ok, err := latm.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
			if !ok || err != nil {
				t.Fatalf("Probe: %v, %v", ok, err)
			}
			d, err := demux(t, data)
			if err != nil {
				t.Fatal(err)
			}
			s := d.Streams()
			if len(s) != 1 || s[0].Codec != "aac" || !bytes.Equal(s[0].Config, f.asc) ||
				s[0].TimeBase != f.rate || s[0].Format.RateHz != f.rate || len(s[0].Format.Layout) != f.ch ||
				s[0].Frames != media.NoTime {
				t.Fatalf("stream %+v", s)
			}
			want := adtsPayloads(t, read(t, f.adts))
			for i := 0; ; i++ {
				p, err := d.ReadPacket()
				if err == io.EOF {
					if i != f.packets {
						t.Fatalf("%d packets, ffprobe reports %d", i, f.packets)
					}
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(p.Data, want[i]) || p.PTS != int64(i)*1024 || p.Duration != 1024 || !p.Sync {
					t.Fatalf("packet %d: pts %d duration %d", i, p.PTS, p.Duration)
				}
			}
			if _, ok := d.(media.PacketSeeker); ok {
				t.Fatal("LOAS must not seek")
			}
			if _, ok := d.(media.StreamLengther); ok {
				t.Fatal("LOAS has no length")
			}
		})
	}
}

func TestDemuxerTruncated(t *testing.T) {
	data := read(t, "sine-48k-mono.loas")
	d, err := demux(t, data[:len(data)-5])
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err = d.ReadPacket(); err != nil {
			break
		}
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("got %v", err)
	}
}

func TestProbeRejects(t *testing.T) {
	data := read(t, "sine-48k-mono.loas")
	for name, in := range map[string][]byte{
		"adts":        read(t, "sine-48k-mono.adts"),
		"empty":       nil,
		"no second":   append(bytes.Clone(data[:256]), 0, 0, 0, 0),
		"cut frame":   data[:100],
		"zero length": {0x56, 0xe0, 0x00, 0, 0},
	} {
		ok, err := latm.Container{}.Probe(t.Context(), bytes.NewReader(in), int64(len(in)))
		if ok || err != nil {
			t.Errorf("%s: Probe %v, %v", name, ok, err)
		}
	}
}

// TestDecodesTone opens the files through media.NewReader, which finds the
// container by probing, and checks that the decoded audio is a 1 kHz sine.
func TestDecodesTone(t *testing.T) {
	for _, f := range fixtures {
		t.Run(f.loas, func(t *testing.T) {
			r, err := media.NewReader[float32](t.Context(), bytes.NewReader(read(t, f.loas)))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if got := r.PCMFormat(); got.RateHz != f.rate || len(got.Layout) != f.ch {
				t.Fatalf("format %v", got)
			}
			var pcm []float64
			for {
				b, err := r.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, v := range b[0] {
					pcm = append(pcm, float64(v))
				}
			}
			// Skip the encoder's priming and the tail.
			pcm = pcm[4096 : len(pcm)-2048]
			total, tone := 0.0, goertzel(pcm, 1000, float64(f.rate))
			for _, v := range pcm {
				total += v * v
			}
			total /= float64(len(pcm))
			if total < 0.001 || tone < 0.95*total {
				t.Fatalf("mean power %.4f, of which 1 kHz %.4f", total, tone)
			}
		})
	}
}

// goertzel returns the power of the sine component at freq.
func goertzel(x []float64, freq, rate float64) float64 {
	w := 2 * math.Pi * freq / rate
	var re, im float64
	for i, v := range x {
		re += v * math.Cos(w*float64(i))
		im += v * math.Sin(w*float64(i))
	}
	n := float64(len(x))
	return 2 * (re*re + im*im) / (n * n)
}
