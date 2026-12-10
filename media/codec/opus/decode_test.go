package opus_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	legacy "github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/opus"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/media/container/mp4"
	"github.com/BeatGlow/audio/media/container/ogg"
)

// source holds what a container hands over: the identification header and
// the packets with the times it gives them.
type source struct {
	name    string
	head    []byte
	packets [][]byte
	skip    int64 // The presented start, in 48 kHz ticks.
	end     int64 // The presented end by the container, or -1.
}

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// demuxSource reads the Opus stream of a file with its container.
func demuxSource(t testing.TB, c media.DemuxContainer, name string) source {
	t.Helper()
	data := readFile(t, "../../../testdata/"+name)
	d, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = d.Close() }()
	head := d.Streams()[0].Config
	s := source{name: name, head: bytes.Clone(head), skip: int64(binary.LittleEndian.Uint16(head[10:])), end: -1}
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return s
		}
		if err != nil {
			t.Fatal(err)
		}
		s.packets = append(s.packets, bytes.Clone(p.Data))
		if p.End != media.NoTime {
			s.end = p.End
		}
	}
}

func oggSource(t testing.TB, name string) source { return demuxSource(t, ogg.Container{}, name) }

func matroskaSource(t testing.TB, name string) source {
	return demuxSource(t, matroska.Container{}, name)
}

func mp4Source(t testing.TB, name string) source {
	return demuxSource(t, mp4.Container{}, name)
}

func packSource(t testing.TB, name string) source {
	t.Helper()
	data := readFile(t, "../../../internal/opus/testdata/"+name+".opuspack")
	s := source{name: name + ".opuspack", head: bytes.Clone(data[:19]), end: -1}
	s.skip = int64(binary.LittleEndian.Uint16(s.head[10:]))
	for data = data[19:]; len(data) > 0; {
		size := int(binary.BigEndian.Uint16(data))
		s.packets = append(s.packets, bytes.Clone(data[2:2+size]))
		data = data[2+size:]
	}
	return s
}

func sources(t testing.TB) []source {
	t.Helper()
	return []source{
		oggSource(t, "opus-stereo.opus"),
		matroskaSource(t, "opus-5-1.webm"),
		matroskaSource(t, "opus-7-1.webm"),
		mp4Source(t, "opus-progressive.mp4"),
		mp4Source(t, "opus-fragmented.mp4"),
		packSource(t, "celt"),
		packSource(t, "hybrid"),
		packSource(t, "silk"),
	}
}

func decodePackets(t testing.TB, s source) (audio.Format, [][]float32) {
	t.Helper()
	d, err := opus.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: opus.ID, Config: s.head, TimeBase: 48000})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	format := d.PCMFormat()
	out := make([][]float32, len(format.Layout))
	emit := func(b audio.Block) error {
		buf, ok := b.(audio.Buffer[float32])
		if !ok {
			t.Fatalf("block of type %T", b)
		}
		for ch := range out {
			out[ch] = append(out[ch], buf[ch]...)
		}
		return nil
	}
	for i, p := range s.packets {
		if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if err := d.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return format, out
}

func same(a, b [][]float32) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if math.Float32bits(a[ch][i]) != math.Float32bits(b[ch][i]) {
				return false
			}
		}
	}
	return true
}

func TestDecodeMatchesPacketDecoder(t *testing.T) {
	for _, s := range sources(t) {
		t.Run(s.name, func(t *testing.T) {
			format, got := decodePackets(t, s)
			if len(got[0]) == 0 {
				t.Fatal("no audio")
			}
			d, err := legacy.NewDecoder(s.head)
			if err != nil {
				t.Fatal(err)
			}
			want := make([][]float32, len(format.Layout))
			for _, p := range s.packets {
				b, err := d.Decode(p)
				if err != nil {
					t.Fatal(err)
				}
				for ch := range want {
					want[ch] = append(want[ch], b[ch]...)
				}
			}
			if !same(got, want) || !format.Equal(d.PCMFormat()) {
				t.Fatal("PCM differs from the packet decoder")
			}
			if s.end >= 0 && int64(len(got[0])) < s.end {
				t.Fatalf("decoded %d frames, the container presents up to %d", len(got[0]), s.end)
			}
		})
	}
}

func TestResetRestartsTheStream(t *testing.T) {
	s := sources(t)[5]
	_, want := decodePackets(t, s)
	d, _ := opus.Codec{}.NewDecoder(t.Context(), media.Stream{Config: s.head})
	var sink [][]float32
	emit := func(b audio.Block) error {
		buf := b.(audio.Buffer[float32])
		sink = append(sink, buf[0])
		return nil
	}
	for _, p := range s.packets[:3] {
		if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Decode(media.Packet{Data: []byte{0xff}}, emit); err == nil {
		t.Fatal("a bad packet decoded")
	}
	if err := d.Decode(media.Packet{Data: s.packets[0]}, emit); err == nil {
		t.Fatal("a decode error is terminal until Reset")
	}
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	got := make([][]float32, len(want))
	emit = func(b audio.Block) error {
		buf := b.(audio.Buffer[float32])
		for ch := range got {
			got[ch] = append(got[ch], buf[ch]...)
		}
		return nil
	}
	for _, p := range s.packets {
		if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
			t.Fatal(err)
		}
	}
	if !same(got, want) {
		t.Fatal("decoding after Reset differs from a fresh decoder")
	}
}

func TestRegistrationPreRollAndErrors(t *testing.T) {
	var found int
	for _, c := range media.Codecs() {
		if c.ID() != opus.ID {
			continue
		}
		found++
		if _, ok := c.(media.DecodeCodec); !ok {
			t.Error("no decoder")
		}
		if _, ok := c.(media.EncodeCodec); !ok {
			t.Error("no encoder")
		}
	}
	if found != 1 || opus.ID != "opus" {
		t.Fatalf("registered %d times as %q", found, opus.ID)
	}
	s := sources(t)[5]
	d, err := opus.Codec{}.NewDecoder(t.Context(), media.Stream{Config: s.head})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := d.(media.PreRoller); !ok || p.PreRoll() != 7680 {
		t.Fatalf("pre-roll: %v", d)
	}
	if _, err := (opus.Codec{}).NewDecoder(nil, media.Stream{Config: s.head}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	if _, err := (opus.Codec{}).NewDecoder(t.Context(), media.Stream{}); err == nil {
		t.Fatal("no header")
	}
	bad := bytes.Clone(s.head)
	bad[18] = 2 // An unknown mapping family.
	if _, err := (opus.Codec{}).NewDecoder(t.Context(), media.Stream{Config: bad}); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("unknown mapping family: %v", err)
	}
}

func BenchmarkDecode(b *testing.B) {
	s := oggSource(b, "opus-stereo.opus")
	b.Run("new", func(b *testing.B) {
		d, _ := opus.Codec{}.NewDecoder(b.Context(), media.Stream{Config: s.head})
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
