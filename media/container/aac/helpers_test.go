package aac_test

import (
	"bytes"
	"io"
	"math"
	"os"
	"testing"

	mp4aac "github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/aac"
)

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

type fixture struct {
	name string
	data []byte
	raw  [][]byte // The access units, when known.
	asc  []byte
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fromMP4 builds an ADTS stream from the access units of an AAC-LC MP4 file.
func fromMP4(t testing.TB, name string) fixture {
	t.Helper()
	r, err := m4a.NewReader(bytes.NewReader(readFile(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	info := r.Info()
	index, ok := mp4aac.ReverseFrequencies[info.SampleRate]
	if !ok {
		t.Fatalf("%s: no ADTS index for %d Hz", name, info.SampleRate)
	}
	f := fixture{name: name + " as ADTS", asc: info.ASC}
	var buf [mpeg4audio.ADTSMaxFrameLength]byte
	for {
		n, err := r.ReadFrameInto(buf[:])
		if err == io.EOF {
			return f
		}
		if err != nil {
			t.Fatal(err)
		}
		head, err := mpeg4audio.BuildADTS(mpeg4audio.ADTSHeader{
			Profile:                1,
			SamplingFrequencyIndex: index,
			ChannelConfiguration:   uint8(info.Channels),
			FrameLength:            n + mpeg4audio.ADTSHeaderSize,
			BufferFullness:         mpeg4audio.ADTSVariableBitRateBufferFullness,
		})
		if err != nil {
			t.Fatal(err)
		}
		f.data = append(append(f.data, head...), buf[:n]...)
		f.raw = append(f.raw, append([]byte(nil), buf[:n]...))
	}
}

// withCRC gives every frame a protection field. The field is skipped, not
// verified.
func withCRC(t testing.TB, data []byte) []byte {
	t.Helper()
	var out []byte
	for len(data) > 0 {
		h, err := mpeg4audio.ParseADTS(data)
		if err != nil || h.FrameLength > len(data) {
			t.Fatalf("invalid ADTS frame: %+v, %v", h, err)
		}
		payload := data[h.PayloadOffset():h.FrameLength]
		data = data[h.FrameLength:]
		h.FrameLength += mpeg4audio.ADTSCRCSize
		head, err := mpeg4audio.BuildADTS(h)
		if err != nil {
			t.Fatal(err)
		}
		head[1] &^= 1
		out = append(append(append(out, head...), 0x12, 0x34), payload...)
	}
	return out
}

func fixtures(t testing.TB) []fixture {
	t.Helper()
	var all []fixture
	file := readFile(t, "aac-48000.adts")
	all = append(all, fixture{name: "aac-48000.adts", data: file})
	for _, name := range []string{
		"aac-lc-stereo-44100.m4a", "aac-48000-progressive.m4a", "aac-48000-fragmented.m4a", "aac-lc-51.m4a",
	} {
		f := fromMP4(t, name)
		all = append(all, f, fixture{name: f.name + " with CRC", data: withCRC(t, f.data), raw: f.raw, asc: f.asc})
	}
	return all
}

type source[T audio.Sample] interface {
	audio.Source[T]
	Close() error
}

func drain[T audio.Sample](src source[T], channels int) ([][]T, error) {
	out := make([][]T, channels)
	buf := make(audio.Buffer[T], channels)
	for ch := range buf {
		buf[ch] = make([]T, 777)
	}
	for {
		n, err := src.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err != nil {
			return out, err
		}
	}
}

func sameBlocks[T audio.Sample](a, b [][]T) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if math.Float64bits(float64(a[ch][i])) != math.Float64bits(float64(b[ch][i])) {
				return false
			}
		}
	}
	return true
}

func openNew[T audio.Sample](t testing.TB, r io.Reader) (source[T], error) {
	d, err := media.NewReader[T](t.Context(), r)
	if err != nil {
		return nil, err
	}
	return d, nil
}

type memFile struct{ buf []byte }

func (m *memFile) Write(p []byte) (int, error) {
	m.buf = append(m.buf, p...)
	return len(p), nil
}

// tone returns planar float32 PCM of n frames.
func tone(channels, n int, seed float64) audio.Buffer[float32] {
	b := make(audio.Buffer[float32], channels)
	for ch := range b {
		b[ch] = make([]float32, n)
		for i := range b[ch] {
			p := 2 * math.Pi * float64(i) * (220 + 90*float64(ch) + seed) / 44100
			b[ch][i] = float32(0.4*math.Sin(p) + 0.1*math.Sin(7.3*p))
		}
	}
	return b
}
