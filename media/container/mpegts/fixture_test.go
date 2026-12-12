package mpegts_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/media/container/mpegts"
)

// The fixtures in testdata were made with ffmpeg, a tool used as a black box,
// from a 1 kHz sine of two seconds:
//
//	ffmpeg -f lavfi -i sine=frequency=1000:sample_rate=48000:duration=2 -c:a aac -b:a 64k -f mpegts aac.ts
//	... -c:a ac3 -b:a 96k -mpegts_m2ts_mode 1 -f mpegts ac3.m2ts
//	... -c:a aac -b:a 64k -mpegts_m2ts_mode 1 -f mpegts aac.m2ts
//	... sample_rate=44100 -c:a mp2 -b:a 128k mp2.ts
//	... sample_rate=44100 -c:a libmp3lame -b:a 128k mp3.ts
//	... -c:a ac3 -b:a 96k ac3.ts
//	... -c:a eac3 -b:a 96k eac3.ts
//	... -f lavfi -i testsrc=size=64x64:rate=10:duration=2 -c:v mpeg2video -b:v 100k -c:a aac video-aac.ts
//
// ffprobe_test.go has the packets that ffprobe -show_packets reports for them.

type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func open(t testing.TB, data []byte, forward bool) media.Demuxer {
	t.Helper()
	in := media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
	if forward {
		in = media.Input{Reader: onlyReader{bytes.NewReader(data)}, Size: -1}
	}
	d, err := mpegts.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var fixtures = []struct {
	name   string
	codec  media.CodecID
	rate   int
	header int64 // Bytes ffprobe counts in a packet and the demuxer strips.
}{
	{"aac.ts", "aac", 48000, 7},
	{"ac3.m2ts", "ac3", 48000, 0},
	{"video-aac.ts", "aac", 48000, 7},
	{"mp3.ts", "mp3", 44100, 0},
	{"ac3.ts", "ac3", 48000, 0},
	{"eac3.ts", "eac3", 48000, 0},
}

func TestFixturePacketsMatchFFprobe(t *testing.T) {
	for _, f := range fixtures {
		for _, forward := range []bool{false, true} {
			t.Run(f.name, func(t *testing.T) {
				want := ffprobePackets[f.name]
				d := open(t, readFile(t, f.name), forward)
				streams := d.Streams()
				if len(streams) != 1 {
					t.Fatalf("%d streams, want only the audio one", len(streams))
				}
				s := streams[0]
				if s.Codec != f.codec || s.Format.RateHz != f.rate || s.TimeBase != f.rate || s.Frames != media.NoTime || s.PreSkip != 0 {
					t.Fatalf("stream %+v", s)
				}
				for i := 0; ; i++ {
					p, err := d.ReadPacket()
					if err == io.EOF {
						if i != len(want) {
							t.Fatalf("%d packets, ffprobe finds %d", i, len(want))
						}
						break
					}
					if err != nil {
						t.Fatalf("packet %d: %v", i, err)
					}
					if i >= len(want) {
						t.Fatalf("packet %d beyond the %d ffprobe finds", i, len(want))
					}
					// The first PTS maps to 0. The demuxer's times are samples, and
					// ffprobe's are ticks of 90 kHz that it rounds on its own.
					ticks := float64(p.PTS) * 90000 / float64(f.rate)
					if diff := ticks - float64(want[i][0]-want[0][0]); math.Abs(diff) > 2 {
						t.Fatalf("packet %d: pts %d samples = %.1f ticks, ffprobe says %d (%.1f off)", i, p.PTS, ticks, want[i][0]-want[0][0], diff)
					}
					if size := int64(len(p.Data)) + f.header; size != want[i][1] {
						t.Fatalf("packet %d: %d bytes, ffprobe says %d", i, size, want[i][1])
					}
					if !p.Sync || p.Duration <= 0 || p.Stream != 0 || p.End != media.NoTime {
						t.Fatalf("packet %d: %+v", i, p)
					}
				}
				if _, ok := d.(media.PacketSeeker); ok {
					t.Error("a transport stream does not seek")
				}
			})
		}
	}
}

// TestM2TSEqualsTS reads the same audio from the 188 and the 192 byte files.
func TestM2TSEqualsTS(t *testing.T) {
	a, b := open(t, readFile(t, "ac3.ts"), false), open(t, readFile(t, "ac3.m2ts"), false)
	for i := 0; ; i++ {
		p, errA := a.ReadPacket()
		q, errB := b.ReadPacket()
		if errA == io.EOF && errB == io.EOF {
			return
		}
		if errA != nil || errB != nil {
			t.Fatalf("packet %d: %v, %v", i, errA, errB)
		}
		if !bytes.Equal(p.Data, q.Data) || p.PTS != q.PTS {
			t.Fatalf("packet %d differs", i)
		}
	}
}

func TestProbeFixtures(t *testing.T) {
	for _, f := range fixtures {
		data := readFile(t, f.name)
		ok, err := mpegts.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if err != nil || !ok {
			t.Errorf("%s: probe %v, %v", f.name, ok, err)
		}
		info, err := media.Probe(t.Context(), bytes.NewReader(data))
		if err != nil || info.Container != mpegts.Name || len(info.Streams) != 1 || info.Streams[0].Codec != f.codec {
			t.Errorf("%s: media.Probe %+v, %v", f.name, info, err)
		}
	}
}

// TestPrivateStreamWithoutDescriptor opens the 192-byte file that ffmpeg
// makes for AAC. It carries the audio as stream type 0x06, private PES data,
// with no descriptor, which names no codec, so the demuxer finds no audio.
func TestPrivateStreamWithoutDescriptor(t *testing.T) {
	data := readFile(t, "aac.m2ts")
	ok, err := mpegts.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil || !ok {
		t.Fatalf("probe %v, %v", ok, err)
	}
	_, err = media.NewReader[float32](t.Context(), bytes.NewReader(data))
	if !errors.Is(err, media.ErrNoAudio) {
		t.Fatalf("media.NewReader: %v", err)
	}
}

func TestLayerIIUnsupported(t *testing.T) {
	data := readFile(t, "mp2.ts")
	_, err := mpegts.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{})
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("an MPEG audio Layer II stream: %v", err)
	}
	if _, err := media.NewReader[float32](t.Context(), bytes.NewReader(data)); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("media.NewReader: %v", err)
	}
}

// crossings estimates the frequency of a signal from its rising zero
// crossings, with a hysteresis against noise.
func frequency(pcm []float32, rate int) float64 {
	n, low := 0, false
	var first, last int
	for i, v := range pcm {
		switch {
		case v < -0.01:
			low = true
		case v > 0.01 && low:
			low = false
			if n == 0 {
				first = i
			}
			last, n = i, n+1
		}
	}
	if n < 2 {
		return 0
	}
	return float64(n-1) * float64(rate) / float64(last-first)
}

// TestDecodeIsAOneKilohertzTone decodes each fixture through media.NewReader,
// which finds the container and the codec by itself, and checks that the
// sine the files were made from comes out.
func TestDecodeIsAOneKilohertzTone(t *testing.T) {
	for _, f := range fixtures {
		t.Run(f.name, func(t *testing.T) {
			data := readFile(t, f.name)
			r, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			format := r.PCMFormat()
			if format.RateHz != f.rate || len(format.Layout) != 1 {
				t.Fatalf("format %+v", format)
			}
			var pcm []float32
			buf := audio.Buffer[float32]{make([]float32, 1000)}
			for {
				n, err := r.ReadFrames(buf)
				pcm = append(pcm, buf[0][:n]...)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			seconds := float64(len(pcm)) / float64(f.rate)
			if seconds < 1.8 || seconds > 2.3 {
				t.Errorf("%.2f s of audio, want about 2", seconds)
			}
			// Skip the encoder's priming at the start.
			if hz := frequency(pcm[min(len(pcm), 4096):], f.rate); math.Abs(hz-1000) > 10 {
				t.Errorf("tone of %.1f Hz, want 1000", hz)
			}
			var peak float32
			for _, v := range pcm[len(pcm)/4 : len(pcm)/2] {
				peak = max(peak, v)
			}
			if peak < 0.1 || peak > 0.15 { // lavfi's sine has an amplitude of 1/8.
				t.Errorf("peak %.3f, want about 0.125", peak)
			}
		})
	}
}

func TestRegistration(t *testing.T) {
	found := false
	for _, c := range media.Containers() {
		if c.Name() == mpegts.Name {
			found = true
			if got := c.Extensions(); len(got) != 3 || got[0] != ".ts" || got[1] != ".m2ts" || got[2] != ".mts" {
				t.Errorf("extensions %v", got)
			}
		}
	}
	if !found || len(media.Mappings(mpegts.Name)) != 4 {
		t.Fatalf("container registered %v, %d mappings", found, len(media.Mappings(mpegts.Name)))
	}
	for _, m := range media.Mappings(mpegts.Name) {
		if _, _, err := m.Describe(media.Stream{Codec: m.Codec()}); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: Describe: %v", m.Codec(), err)
		}
	}
}
