package truehd_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	truehdcore "github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/truehd"
	_ "github.com/BeatGlow/audio/media/container/truehd"
)

var names = []string{
	"48000-2.1.thd", "48000-3.0.thd", "48000-3.1.thd", "48000-4.0.thd", "48000-4.1.thd",
	"48000-5.0-side.thd", "48000-51.thd", "48000-71.thd", "48000-71-objects.thd", "96000-stereo.thd",
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../internal/truehd/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func split(t testing.TB, data []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) != 0 {
		size, err := truehdcore.AccessUnitSize(data)
		if err != nil || size > len(data) {
			t.Fatalf("bad access unit: %v", err)
		}
		out = append(out, data[:size])
		data = data[size:]
	}
	return out
}

// readerPCM decodes a standalone stream through media.NewReader.
func readerPCM(t testing.TB, data []byte) (audio.Format, [][]int32) {
	t.Helper()
	d, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	format := d.PCMFormat()
	out := make([][]int32, len(format.Layout))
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

func decodeAll(t testing.TB, d media.PacketDecoder, packets [][]byte) [][]int32 {
	t.Helper()
	out := make([][]int32, len(d.PCMFormat().Layout))
	emit := func(b audio.Block) error {
		buf, ok := b.(audio.Buffer[int32])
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

func equal(a, b [][]int32) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if !bytes.Equal(asBytes(a[ch]), asBytes(b[ch])) {
			return false
		}
	}
	return true
}

func asBytes(s []int32) []byte {
	out := make([]byte, 0, 4*len(s))
	for _, v := range s {
		out = append(out, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	return out
}

func TestDecodeMatchesReader(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			data := readFile(t, name)
			format, want := readerPCM(t, data)
			d, err := truehd.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: truehd.ID, Format: format})
			if err != nil {
				t.Fatal(err)
			}
			if !d.PCMFormat().Equal(format) {
				t.Fatalf("format %+v, reader %+v", d.PCMFormat(), format)
			}
			got := decodeAll(t, d, split(t, data))
			if !equal(got, want) || len(got[0]) == 0 {
				t.Fatalf("PCM differs: %d frames, reader %d", len(got[0]), len(want[0]))
			}
			// Reset starts over at the first access unit.
			if err := d.Reset(); err != nil {
				t.Fatal(err)
			}
			if again := decodeAll(t, d, split(t, data)); !equal(again, want) {
				t.Fatal("PCM differs after Reset")
			}
			if err := d.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResetNeedsMajorSync(t *testing.T) {
	data := readFile(t, "48000-51.thd")
	packets := split(t, data)
	format, _ := readerPCM(t, data)
	d, err := truehd.Codec{}.NewDecoder(t.Context(), media.Stream{Format: format})
	if err != nil {
		t.Fatal(err)
	}
	emit := func(audio.Block) error { return nil }
	if err := d.Decode(media.Packet{Data: packets[0]}, emit); err != nil {
		t.Fatal(err)
	}
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	err = d.Decode(media.Packet{Data: packets[1]}, emit)
	if err == nil || errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("an access unit without a major sync after Reset: %v", err)
	}
}

func TestErrorsAreTerminalUntilReset(t *testing.T) {
	data := readFile(t, "48000-51.thd")
	packets := split(t, data)
	format, _ := readerPCM(t, data)
	d, err := truehd.Codec{}.NewDecoder(t.Context(), media.Stream{Format: format})
	if err != nil {
		t.Fatal(err)
	}
	emit := func(audio.Block) error { return nil }
	bad := bytes.Clone(packets[0])
	bad[20] ^= 1
	if err := d.Decode(media.Packet{Data: bad}, emit); err == nil {
		t.Fatal("damaged major sync")
	}
	if err := d.Decode(media.Packet{Data: packets[0]}, emit); err == nil {
		t.Fatal("the error is not terminal")
	}
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(media.Packet{Data: packets[0]}, emit); err != nil {
		t.Fatalf("after Reset: %v", err)
	}
}

func TestFormatChecks(t *testing.T) {
	data := readFile(t, "48000-51.thd")
	packets := split(t, data)
	format, _ := readerPCM(t, data)
	emit := func(audio.Block) error { return nil }

	wrong := format.Clone()
	wrong.Layout = wrong.Layout[:4]
	d, err := truehd.Codec{}.NewDecoder(t.Context(), media.Stream{Format: wrong})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(media.Packet{Data: packets[0]}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("layout mismatch: %v", err)
	}
	wrong = format.Clone()
	wrong.RateHz = 96000
	d, _ = truehd.Codec{}.NewDecoder(t.Context(), media.Stream{Format: wrong})
	if err := d.Decode(media.Packet{Data: packets[0]}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("rate mismatch: %v", err)
	}
	// A format change inside the stream is unsupported on both counts.
	d, _ = truehd.Codec{}.NewDecoder(t.Context(), media.Stream{Format: format})
	if err := d.Decode(media.Packet{Data: packets[0]}, emit); err != nil {
		t.Fatal(err)
	}
	other := split(t, readFile(t, "48000-71.thd"))[0]
	if err := d.Decode(media.Packet{Data: other}, emit); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("format change: %v", err)
	}
}

func TestNewDecoderChecks(t *testing.T) {
	format, _ := readerPCM(t, readFile(t, "48000-51.thd"))
	c := truehd.Codec{}
	if c.ID() != "truehd" || truehd.ID != "truehd" {
		t.Fatal("ID")
	}
	if _, err := c.NewDecoder(nil, media.Stream{Format: format}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.NewDecoder(ctx, media.Stream{Format: format}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if _, err := c.NewDecoder(t.Context(), media.Stream{Format: format, Config: []byte{1}}); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("config: %v", err)
	}
	if _, err := c.NewDecoder(t.Context(), media.Stream{}); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("no format: %v", err)
	}
	found := false
	for _, k := range media.Codecs() {
		found = found || k.ID() == truehd.ID
	}
	if !found {
		t.Fatal("codec not registered")
	}
	if _, ok := any(c).(media.EncodeCodec); ok {
		t.Fatal("there is no encoder")
	}
	d, _ := c.NewDecoder(t.Context(), media.Stream{Format: format})
	if _, ok := d.(media.PreRoller); ok {
		t.Fatal("lossless decoding needs no pre-roll")
	}
	// Cancellation between packets.
	ctx, cancel = context.WithCancel(t.Context())
	d, _ = c.NewDecoder(ctx, media.Stream{Format: format})
	cancel()
	if err := d.Decode(media.Packet{Data: split(t, readFile(t, "48000-51.thd"))[0]}, func(audio.Block) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled between packets: %v", err)
	}
}
