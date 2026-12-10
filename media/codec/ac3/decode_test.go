package ac3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/ac3"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/media/container/matroska"
)

type stream struct {
	name    string
	data    []byte // The standalone stream.
	packets [][]byte
	enhance bool
}

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// split cuts a standalone stream into packets: an independent syncframe with
// the dependent ones after it.
func split(t testing.TB, data []byte, enhanced bool) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) != 0 {
		size, err := dolby.SyncframeSize(data)
		if err != nil || size > len(data) {
			t.Fatalf("bad syncframe: %v", err)
		}
		end := size
		for enhanced && end < len(data) && dolby.IsDependent(data[end:]) {
			next, err := dolby.SyncframeSize(data[end:])
			if err != nil {
				t.Fatal(err)
			}
			end += next
		}
		out = append(out, data[:end])
		data = data[end:]
	}
	return out
}

// matroskaPackets reads the access units of a Matroska file's Dolby track.
func matroskaPackets(t testing.TB, name string) [][]byte {
	t.Helper()
	data := readFile(t, "../../../testdata/"+name)
	d, err := matroska.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = d.Close() }()
	var out [][]byte
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, bytes.Clone(p.Data))
	}
}

func streams(t testing.TB) []stream {
	t.Helper()
	dir := "../../../internal/dolby/testdata/"
	var out []stream
	for _, n := range []string{"tones-4.0.ac3", "tones-5.1.ac3", "tone-mono.eac3", "tones-7.1-additive.eac3", "tones-7.1-replacement.eac3"} {
		data := readFile(t, dir+n)
		enhanced := dolby.IsEnhanced(data)
		out = append(out, stream{name: n, data: data, packets: split(t, data, enhanced), enhance: enhanced})
	}
	for n, enhanced := range map[string]bool{"matroska-ac3.mka": false, "matroska-eac3.mka": true, "matroska-eac3-71.mka": true} {
		p := matroskaPackets(t, n)
		out = append(out, stream{name: n, data: bytes.Join(p, nil), packets: p, enhance: enhanced})
	}
	return out
}

func codecFor(enhanced bool) ac3.Codec { return ac3.Codec{Enhanced: enhanced} }

// readerPCM decodes a stream with media.NewReader.
func readerPCM(t testing.TB, data []byte) (audio.Format, [][]float32) {
	t.Helper()
	d, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	format := d.PCMFormat()
	out := make([][]float32, len(format.Layout))
	for {
		b, err := d.NextBlock()
		for ch := range out {
			if len(b) > ch {
				out[ch] = append(out[ch], b[ch]...)
			}
		}
		if err == io.EOF {
			return format, out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func decodeAll(t testing.TB, d media.PacketDecoder, packets [][]byte) [][]float32 {
	t.Helper()
	out := make([][]float32, len(d.PCMFormat().Layout))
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

func TestDecodeMatchesReader(t *testing.T) {
	for _, s := range streams(t) {
		t.Run(s.name, func(t *testing.T) {
			format, want := readerPCM(t, s.data)
			c := codecFor(s.enhance)
			d, err := c.NewDecoder(t.Context(), media.Stream{Codec: c.ID(), Format: format, TimeBase: format.RateHz})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			if !d.PCMFormat().Equal(format) {
				t.Fatalf("format %+v, reader %+v", d.PCMFormat(), format)
			}
			got := decodeAll(t, d, s.packets)
			if len(got[0]) == 0 || !same(got, want) {
				t.Fatalf("PCM differs: %d frames, reader %d", len(got[0]), len(want[0]))
			}
		})
	}
}

func TestResetRestartsTheProgram(t *testing.T) {
	s := streams(t)[4] // 7.1 with a dependent substream.
	format, _ := readerPCM(t, s.data)
	c := codecFor(true)
	st := media.Stream{Codec: c.ID(), Format: format, TimeBase: format.RateHz}
	fresh, _ := c.NewDecoder(t.Context(), st)
	want := decodeAll(t, fresh, s.packets)
	d, _ := c.NewDecoder(t.Context(), st)
	decodeAll(t, d, s.packets[:2])
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	if got := decodeAll(t, d, s.packets); !same(got, want) {
		t.Fatal("decoding after Reset differs from a fresh decoder")
	}
}

func TestRegistrationAndPreRoll(t *testing.T) {
	ids := map[media.CodecID]bool{}
	for _, c := range media.Codecs() {
		if _, ok := c.(media.DecodeCodec); ok {
			ids[c.ID()] = true
		}
		if _, ok := c.(media.EncodeCodec); ok && (c.ID() == "ac3" || c.ID() == "eac3") {
			t.Fatalf("%s has no encoder", c.ID())
		}
	}
	if !ids[ac3.ID] || !ids[ac3.EnhancedID] || ac3.ID != "ac3" || ac3.EnhancedID != "eac3" {
		t.Fatalf("registered %v", ids)
	}
	s := streams(t)[1]
	format, _ := readerPCM(t, s.data)
	d, err := ac3.Codec{}.NewDecoder(t.Context(), media.Stream{Format: format})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := d.(media.PreRoller); !ok || p.PreRoll() != 1536 {
		t.Fatalf("pre-roll: %v", d)
	}
	if f := d.PCMFormat(); f.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		t.Fatalf("encoding %+v", f.Encoding)
	}
}

func TestStreamValidation(t *testing.T) {
	s := streams(t)[1]
	format, _ := readerPCM(t, s.data)
	c := ac3.Codec{}
	if _, err := c.NewDecoder(nil, media.Stream{Format: format}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.NewDecoder(ctx, media.Stream{Format: format}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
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
	d, _ := c.NewDecoder(t.Context(), media.Stream{Format: other})
	if err := d.Decode(media.Packet{Data: s.packets[0]}, func(audio.Block) error { return nil }); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("layout mismatch: %v", err)
	}
	other = format.Clone()
	other.RateHz = 44100
	d, _ = c.NewDecoder(t.Context(), media.Stream{Format: other})
	if err := d.Decode(media.Packet{Data: s.packets[0]}, func(audio.Block) error { return nil }); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("rate mismatch: %v", err)
	}
}

func TestDecodeErrors(t *testing.T) {
	s := streams(t)[1]
	format, _ := readerPCM(t, s.data)
	c := ac3.Codec{}
	st := media.Stream{Format: format}
	sink := func(audio.Block) error { return nil }
	mutated := func(edit func([]byte)) media.Packet {
		p := bytes.Clone(s.packets[0])
		edit(p)
		return media.Packet{Data: p}
	}

	d, _ := c.NewDecoder(t.Context(), st)
	if err := d.Decode(media.Packet{}, sink); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("empty packet: %v", err)
	}
	d, _ = c.NewDecoder(t.Context(), st)
	if err := d.Decode(media.Packet{Data: s.packets[0][:100]}, sink); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short packet: %v", err)
	}
	d, _ = c.NewDecoder(t.Context(), st)
	err := d.Decode(mutated(func(b []byte) { b[12] ^= 1 }), sink)
	if err == nil || errors.Is(err, media.ErrUnsupported) || !errors.Is(err, dolby.ErrFormat) {
		t.Fatalf("crc: %v", err)
	}
	// The error is terminal for the program until Reset.
	if err := d.Decode(media.Packet{Data: s.packets[0]}, sink); err == nil {
		t.Fatal("decoded after an error")
	}
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(media.Packet{Data: s.packets[0]}, sink); err != nil {
		t.Fatalf("after Reset: %v", err)
	}

	d, _ = c.NewDecoder(t.Context(), st)
	err = d.Decode(mutated(func(b []byte) { b[5] = b[5]&7 | 9<<3 }), sink)
	if !errors.Is(err, media.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("bsid 9: %v", err)
	}

	// An E-AC-3 stream's decoder refuses AC-3 syncframes.
	e := ac3.Codec{Enhanced: true}
	d, _ = e.NewDecoder(t.Context(), st)
	if err := d.Decode(media.Packet{Data: s.packets[0]}, sink); err == nil {
		t.Fatal("E-AC-3 decoder took an AC-3 packet")
	}

	// A failing emit and a canceled context stop the decode.
	want := errors.New("stop")
	d, _ = c.NewDecoder(t.Context(), st)
	if err := d.Decode(media.Packet{Data: s.packets[0]}, func(audio.Block) error { return want }); !errors.Is(err, want) {
		t.Fatalf("emit error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d, _ = c.NewDecoder(ctx, st)
	cancel()
	if err := d.Decode(media.Packet{Data: s.packets[0]}, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func BenchmarkDecode(b *testing.B) {
	data := readFile(b, "../../../internal/dolby/testdata/tones-5.1.ac3")
	packets := split(b, data, false)
	format, _ := readerPCM(b, data)
	d, err := ac3.Codec{}.NewDecoder(b.Context(), media.Stream{Format: format})
	if err != nil {
		b.Fatal(err)
	}
	emit := func(audio.Block) error { return nil }
	b.ReportAllocs()
	for b.Loop() {
		_ = d.Reset()
		for _, p := range packets {
			if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// TestMatroskaAccessUnits decodes the access units of the Matroska fixtures
// and compares them with the Matroska reader. The reader trims the 256
// samples of the encoder's start delay from the two files ffmpeg wrote and
// the discard padding at their ends, so the comparison skips them.
func TestMatroskaAccessUnits(t *testing.T) {
	for _, tc := range []struct {
		name     string
		enhanced bool
		skip     int
	}{{"matroska-ac3.mka", false, 256}, {"matroska-eac3.mka", true, 256}, {"matroska-eac3-71.mka", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			mka := readFile(t, "../../../testdata/"+tc.name)
			ld, err := media.NewReader[float32](t.Context(), bytes.NewReader(mka))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ld.Close() }()
			format := ld.PCMFormat()
			want := make([][]float32, len(format.Layout))
			for {
				b, err := ld.NextBlock()
				for ch := range want {
					if len(b) > ch {
						want[ch] = append(want[ch], b[ch]...)
					}
				}
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			c := codecFor(tc.enhanced)
			d, err := c.NewDecoder(t.Context(), media.Stream{Format: format})
			if err != nil {
				t.Fatal(err)
			}
			got := decodeAll(t, d, matroskaPackets(t, tc.name))
			if len(got[0]) < tc.skip+len(want[0]) {
				t.Fatalf("%d frames, reader %d after %d trimmed", len(got[0]), len(want[0]), tc.skip)
			}
			for ch := range got {
				got[ch] = got[ch][tc.skip : tc.skip+len(want[ch])]
			}
			if !same(got, want) {
				t.Fatal("PCM differs from the Matroska reader")
			}
		})
	}
}
