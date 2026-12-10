package dts_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	idts "github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/dts"
	"github.com/BeatGlow/audio/media/container/matroska"
)

var files = []string{
	"matroska-dts-core-51.mka",
	"matroska-dts-core-vq-adpcm-51.mka",
	"matroska-dts-xll-51.mka",
	"matroska-dts-xll-residual-71.mka",
}

type source struct {
	name    string
	data    []byte
	packets [][]byte
}

func matroskaSource(t testing.TB, name string) source {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	d, err := matroska.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = d.Close() }()
	s := source{name: name, data: data}
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return s
		}
		if err != nil {
			t.Fatal(err)
		}
		s.packets = append(s.packets, bytes.Clone(p.Data))
	}
}

func newDecoder(t testing.TB, s source) media.PacketDecoder {
	t.Helper()
	format, err := dts.FormatOf(s.packets[0])
	if err != nil {
		t.Fatal(err)
	}
	d, err := dts.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: dts.ID, Format: format, TimeBase: format.RateHz})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// decode runs the packets and returns the samples as float64, whatever the
// block type, so Core and XLL compare the same way.
func decode(t testing.TB, d media.PacketDecoder, packets [][]byte) [][]float64 {
	t.Helper()
	out := make([][]float64, len(d.PCMFormat().Layout))
	emit := func(b audio.Block) error {
		switch b := b.(type) {
		case audio.Buffer[float32]:
			for ch := range out {
				for _, v := range b[ch] {
					out[ch] = append(out[ch], float64(v))
				}
			}
		case audio.Buffer[int32]:
			for ch := range out {
				for _, v := range b[ch] {
					out[ch] = append(out[ch], float64(v))
				}
			}
		default:
			t.Fatalf("block of type %T", b)
		}
		return nil
	}
	for i, p := range packets {
		if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if err := d.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return out
}

// The elementary streams of the decoder's own fixtures, split into access
// units as an elementary stream reader would, decode as the packet decoder
// underneath does.
func TestElementaryStreamsMatchTheInternalDecoder(t *testing.T) {
	names, err := os.ReadDir("../../../internal/dts/testdata")
	if err != nil {
		t.Fatal(err)
	}
	var decoded int
	for _, entry := range names {
		if !strings.HasSuffix(entry.Name(), ".dts") {
			continue
		}
		data, err := os.ReadFile("../../../internal/dts/testdata/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		var packets [][]byte
		for len(data) > 0 {
			size, _, err := idts.UnitSize(data, true)
			if err != nil {
				break
			}
			packets = append(packets, data[:size])
			data = data[size:]
		}
		if len(packets) == 0 {
			t.Logf("%s: no access unit to split", entry.Name())
			continue
		}
		s := source{name: entry.Name(), packets: packets}
		ref, err := idts.NewDecoder(packets[0])
		if err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
		want := make([][]float64, len(ref.PCMFormat().Layout))
		for i, p := range packets {
			out, err := ref.Decode(p)
			if err != nil {
				t.Fatalf("%s packet %d: %v", entry.Name(), i, err)
			}
			switch b := out.(type) {
			case audio.Buffer[float32]:
				for ch := range want {
					for _, v := range b[ch] {
						want[ch] = append(want[ch], float64(v))
					}
				}
			case audio.Buffer[int32]:
				for ch := range want {
					for _, v := range b[ch] {
						want[ch] = append(want[ch], float64(v))
					}
				}
			}
		}
		got := decode(t, newDecoder(t, s), packets)
		for ch := range want {
			if !slices.Equal(got[ch], want[ch]) {
				t.Fatalf("%s channel %d differs", entry.Name(), ch)
			}
		}
		decoded++
	}
	if decoded < 10 {
		t.Fatalf("only %d streams decoded", decoded)
	}
}

func TestResetStartsTheStreamAgain(t *testing.T) {
	for _, name := range []string{files[0], files[2]} {
		s := matroskaSource(t, name)
		want := decode(t, newDecoder(t, s), s.packets)
		d := newDecoder(t, s)
		decode(t, d, s.packets[:2])
		if err := d.Reset(); err != nil {
			t.Fatal(err)
		}
		got := decode(t, d, s.packets)
		for ch := range want {
			if !slices.Equal(got[ch], want[ch]) {
				t.Fatalf("%s: decoding after Reset differs from a fresh decoder", name)
			}
		}
	}
}

func TestRegistrationPreRollAndErrors(t *testing.T) {
	var found int
	for _, c := range media.Codecs() {
		if c.ID() != dts.ID {
			continue
		}
		found++
		if _, ok := c.(media.EncodeCodec); ok {
			t.Error("dts has no encoder")
		}
		if _, ok := c.(media.DecodeCodec); !ok {
			t.Error("no decoder")
		}
	}
	if found != 1 || dts.ID != "dts" {
		t.Fatalf("registered %d times as %q", found, dts.ID)
	}
	s := matroskaSource(t, files[0])
	format, _ := dts.FormatOf(s.packets[0])
	d := newDecoder(t, s)
	if p, ok := d.(media.PreRoller); !ok || p.PreRoll() != 8192 {
		t.Fatalf("pre-roll: %v", d)
	}
	c := dts.Codec{}
	if _, err := c.NewDecoder(nil, media.Stream{Format: format}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	if _, err := c.NewDecoder(t.Context(), media.Stream{Format: format, Config: []byte{1}}); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("configuration: %v", err)
	}
	if _, err := c.NewDecoder(t.Context(), media.Stream{}); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("no format: %v", err)
	}
	// The first packet must agree with the stream.
	other := format.Clone()
	other.Layout = other.Layout[:2]
	d, _ = c.NewDecoder(t.Context(), media.Stream{Format: other})
	if err := d.Decode(media.Packet{Data: s.packets[0]}, func(audio.Block) error { return nil }); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("layout mismatch: %v", err)
	}
	// Garbage is an error, not a panic.
	d = newDecoder(t, s)
	if err := d.Decode(media.Packet{Data: []byte("not a DTS frame")}, func(audio.Block) error { return nil }); err == nil {
		t.Fatal("garbage decoded")
	}
	if _, err := dts.FormatOf([]byte{1, 2, 3, 4, 5}); err == nil {
		t.Fatal("garbage has a format")
	}
}

func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{files[0], files[2]} {
		s := matroskaSource(b, name)
		b.Run(name+"/new", func(b *testing.B) {
			d := newDecoder(b, s)
			emit := func(audio.Block) error { return nil }
			b.ReportAllocs()
			for b.Loop() {
				_ = d.Reset()
				for _, p := range s.packets {
					if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
