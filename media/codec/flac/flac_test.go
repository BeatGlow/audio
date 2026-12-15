package flac_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/flac"
)

var ctx = context.Background()

func codec(t testing.TB) media.Codec {
	t.Helper()
	c, ok := media.LookupCodec(flac.ID)
	if !ok {
		t.Fatal("flac is not registered")
	}
	return c
}

func format(rate int, layout audio.Layout, bits int) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits}}
}

// signal makes planes of noise and tones inside the bit depth.
func signal(f audio.Format, frames int) audio.Buffer[int32] {
	buf := make(audio.Buffer[int32], len(f.Layout))
	span := int64(1) << (f.Encoding.Bits - 1)
	state := uint64(frames) + 12345
	for ch := range buf {
		buf[ch] = make([]int32, frames)
		for i := range buf[ch] {
			state = state*6364136223846793005 + 1442695040888963407
			v := int64(i%200-100)*(span/400) + int64(state>>40)%32 - 16
			if i%7000 > 6000 {
				v = int64(state>>20) % span
			}
			buf[ch][i] = int32(min(max(v, -span), span-1))
		}
	}
	return buf
}

type encoded struct {
	packets []media.Packet
	data    [][]byte
	before  media.Stream
	final   media.Stream
}

func encode(t testing.TB, f audio.Format, in audio.Buffer[int32], o media.EncodeOptions, batch int) encoded {
	t.Helper()
	enc, err := codec(t).(media.EncodeCodec).NewEncoder(ctx, f, o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	var out encoded
	out.before = enc.Stream()
	emit := func(p media.Packet) error {
		out.data = append(out.data, bytes.Clone(p.Data))
		p.Data = nil
		out.packets = append(out.packets, p)
		return nil
	}
	for at := 0; at < in.Frames(); at += batch {
		part := make(audio.Buffer[int32], len(in))
		for ch := range in {
			part[ch] = in[ch][at:min(at+batch, in.Frames())]
		}
		if err := enc.Encode(part, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatalf("second flush: %v", err)
	}
	out.final = enc.Stream()
	return out
}

func decoder(t testing.TB, s media.Stream) media.PacketDecoder {
	t.Helper()
	d, err := codec(t).(media.DecodeCodec).NewDecoder(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func decodeAll(t testing.TB, d media.PacketDecoder, e encoded) audio.Buffer[int32] {
	t.Helper()
	out := make(audio.Buffer[int32], len(d.PCMFormat().Layout))
	for i, data := range e.data {
		p := e.packets[i]
		p.Data = data
		err := d.Decode(p, func(b audio.Block) error {
			blk := b.(audio.Buffer[int32])
			for ch := range out {
				out[ch] = append(out[ch], blk[ch]...)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	layouts := []audio.Layout{
		audio.MonoLayout, audio.StereoLayout, audio.LayoutFromMask(6, 0x3f), audio.LayoutFromMask(8, 0),
		{"channel-1", "channel-3", "channel-2"}, {audio.FrontRight, audio.FrontLeft}, {"x", audio.FrontRight, "y", audio.FrontLeft},
	}
	for _, layout := range layouts {
		for _, bits := range []int{8, 16, 24, 32} {
			for _, frames := range []int{0, 1, 4095, 4096, 4097, 12_000} {
				f := format(44100, layout, bits)
				in := signal(f, frames)
				e := encode(t, f, in, media.EncodeOptions{}, 1111)
				s := e.final
				if !slices.Equal(s.Format.Layout, layout) || s.Codec != flac.ID || s.TimeBase != 44100 || s.Frames != int64(frames) {
					t.Fatalf("final stream = %+v", s)
				}
				d := decoder(t, s)
				if got := d.PCMFormat(); !got.Equal(f) {
					t.Fatalf("decoder format = %+v, want %+v", got, f)
				}
				if got := decodeAll(t, d, e); !buffersEqual(got, in) {
					t.Fatalf("%v %d-bit %d frames: decoded PCM differs", layout, bits, frames)
				}
				// Packets are contiguous frames from zero.
				var pts int64
				for i, p := range e.packets {
					if p.PTS != pts || p.Duration <= 0 || !p.Sync || p.End != media.NoTime || p.Offset != -1 {
						t.Fatalf("packet %d = %+v", i, p)
					}
					pts += p.Duration
				}
				if pts != int64(frames) {
					t.Fatalf("packets cover %d frames, want %d", pts, frames)
				}
			}
		}
	}
}

func buffersEqual(a, b audio.Buffer[int32]) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if !slices.Equal(a[ch], b[ch]) {
			return false
		}
	}
	return true
}

// TestStreamInfo checks the format and totals in the final Config.
func TestStreamInfo(t *testing.T) {
	for _, f := range []audio.Format{
		format(44100, audio.StereoLayout, 16), format(96000, audio.LayoutFromMask(6, 0x3f), 24), format(8000, audio.MonoLayout, 8),
	} {
		for _, frames := range []int{0, 1, 5000, 12_345} {
			in := signal(f, frames)
			e := encode(t, f, in, media.EncodeOptions{FinalConfig: true}, 999)
			cfg := e.final.Config
			packed := uint64(cfg[10])<<56 | uint64(cfg[11])<<48 | uint64(cfg[12])<<40 | uint64(cfg[13])<<32 |
				uint64(cfg[14])<<24 | uint64(cfg[15])<<16 | uint64(cfg[16])<<8 | uint64(cfg[17])
			if rate, ch, depth, total := int(packed>>44), int(packed>>41&7)+1, int(packed>>36&31)+1, int64(packed&(1<<36-1)); rate != f.RateHz ||
				ch != len(f.Layout) || depth != f.Encoding.Bits || total != int64(frames) {
				t.Errorf("%d frames: Config says %d Hz, %d channels, %d bits, %d frames", frames, rate, ch, depth, total)
			}
			// Before the first packet the Config has no totals.
			if len(e.before.Config) != 34 || !bytes.Equal(e.before.Config[18:], make([]byte, 16)) ||
				!bytes.Equal(e.before.Config[4:10], make([]byte, 6)) || e.before.Frames != media.NoTime {
				t.Errorf("stream before = %+v", e.before)
			}
			// Without FinalConfig the checksum stays zero.
			if plain := encode(t, f, in, media.EncodeOptions{}, 999); !bytes.Equal(plain.final.Config[18:], make([]byte, 16)) ||
				!bytes.Equal(plain.final.Config[:18], e.final.Config[:18]) {
				t.Error("a forward-only encoder wrote a checksum or other totals differ")
			}
			// A declared length is in the Config from the start.
			known := encode(t, f, in, media.EncodeOptions{Frames: int64(frames), FramesKnown: true, FinalConfig: true}, 999)
			if known.before.Frames != int64(frames) || known.before.Config[4:10][0] != 0 {
				t.Errorf("declared stream before = %+v", known.before)
			}
			if !bytes.Equal(known.final.Config, e.final.Config) {
				t.Error("declared length changed the final Config")
			}
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	f := format(44100, audio.StereoLayout, 16)
	in := signal(f, 9000)
	e := encode(t, f, in, media.EncodeOptions{}, 4096)
	good := e.data[0]
	decodePacket := func(s media.Stream, p media.Packet) error {
		d, err := codec(t).(media.DecodeCodec).NewDecoder(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = d.Close() }()
		return d.Decode(p, func(audio.Block) error { return nil })
	}
	decode := func(s media.Stream, data []byte) error {
		return decodePacket(s, media.Packet{Data: data})
	}
	if err := decode(e.final, good); err != nil {
		t.Fatal(err)
	}
	flip := func(i int) []byte { b := bytes.Clone(good); b[i] ^= 0x10; return b }
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"empty":              {nil, io.ErrUnexpectedEOF},
		"cut header":         {good[:5], io.ErrUnexpectedEOF},
		"cut data":           {good[:len(good)/2], io.ErrUnexpectedEOF},
		"cut checksum":       {good[:len(good)-1], io.ErrUnexpectedEOF},
		"damaged data":       {flip(len(good) / 2), core.ErrCRCMismatch},
		"damaged checksum":   {flip(len(good) - 1), core.ErrCRCMismatch},
		"damaged header crc": {flip(5), core.ErrCRCMismatch},
		"not a frame":        {bytes.Repeat([]byte{0x55}, 100), nil},
	} {
		err := decode(e.final, c.data)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", name, err, c.want)
		}
	}
	if err := decode(e.final, append(bytes.Clone(good), 0, 1, 2)); err == nil {
		t.Error("bytes after the frame were accepted")
	}

	// A packet the demuxer checked skips the CRC-16 but keeps the CRC-8 of
	// the header.
	if err := decodePacket(e.final, media.Packet{Data: flip(len(good) - 1), Checked: true}); err != nil {
		t.Errorf("checked packet with a damaged CRC-16: %v", err)
	}
	if err := decodePacket(e.final, media.Packet{Data: flip(5), Checked: true}); !errors.Is(err, core.ErrCRCMismatch) {
		t.Errorf("checked packet with a damaged header CRC-8: %v, want %v", err, core.ErrCRCMismatch)
	}

	// A frame of another format than STREAMINFO.
	other := format(48000, audio.StereoLayout, 16)
	if err := decode(encode(t, other, signal(other, 100), media.EncodeOptions{}, 100).final, good); err == nil {
		t.Error("a frame of another rate was accepted")
	}
	mono := format(44100, audio.MonoLayout, 16)
	if err := decode(encode(t, mono, signal(mono, 100), media.EncodeOptions{}, 100).final, good); err == nil {
		t.Error("a frame of another channel count was accepted")
	}
}

func TestNewDecoderRejects(t *testing.T) {
	f := format(44100, audio.StereoLayout, 16)
	s := encode(t, f, signal(f, 10), media.EncodeOptions{}, 10).final
	dec := codec(t).(media.DecodeCodec)
	for name, mutate := range map[string]func(*media.Stream){
		"codec":         func(s *media.Stream) { s.Codec = "opus" },
		"short config":  func(s *media.Stream) { s.Config = s.Config[:33] },
		"no config":     func(s *media.Stream) { s.Config = nil },
		"zero rate":     func(s *media.Stream) { s.Config = make([]byte, 34) },
		"layout length": func(s *media.Stream) { s.Format.Layout = audio.MonoLayout },
		"tiny depth": func(s *media.Stream) {
			s.Config = bytes.Clone(s.Config)
			s.Config[12] &^= 0xf0
			s.Config[13] &^= 0xf0
		},
	} {
		c := s
		c.Config = bytes.Clone(s.Config)
		c.Format = s.Format.Clone()
		mutate(&c)
		if _, err := dec.NewDecoder(ctx, c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	//nolint:staticcheck // A nil context is the case under test.
	if _, err := dec.NewDecoder(nil, s); !errors.Is(err, audio.ErrNilContext) {
		t.Errorf("nil context: %v", err)
	}

	// Without a layout, the default for the channel count applies.
	s.Format.Layout = nil
	d, err := dec.NewDecoder(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.PCMFormat().Layout; !slices.Equal(got, audio.StereoLayout) {
		t.Errorf("layout = %v", got)
	}
}

func TestDecoderCancelAndLifecycle(t *testing.T) {
	f := format(44100, audio.StereoLayout, 16)
	e := encode(t, f, signal(f, 5000), media.EncodeOptions{}, 5000)
	c, cancel := context.WithCancel(ctx)
	d, err := codec(t).(media.DecodeCodec).NewDecoder(c, e.final)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := d.Decode(media.Packet{Data: e.data[0]}, func(audio.Block) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled decode: %v", err)
	}
	if err := d.Flush(nil); err != nil {
		t.Error(err)
	}
	if err := d.Reset(); err != nil {
		t.Error(err)
	}
	if err := d.Close(); err != nil {
		t.Error(err)
	}
	// The format is the caller's own copy.
	d2 := decoder(t, e.final)
	got := d2.PCMFormat()
	got.Layout[0] = "changed"
	if d2.PCMFormat().Layout[0] == "changed" {
		t.Error("PCMFormat shares its layout")
	}
	// An emit error stops the decode and comes back.
	boom := errors.New("boom")
	if err := d2.Decode(media.Packet{Data: e.data[0]}, func(audio.Block) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("emit error: %v", err)
	}
}

func TestEncoderRejects(t *testing.T) {
	enc := codec(t).(media.EncodeCodec)
	ok := format(44100, audio.StereoLayout, 16)
	for name, f := range map[string]audio.Format{
		"float":     {RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}},
		"unsigned":  {RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}},
		"7 bits":    format(44100, audio.StereoLayout, 7),
		"33 bits":   format(44100, audio.StereoLayout, 33),
		"no rate":   format(0, audio.StereoLayout, 16),
		"high rate": format(1<<20, audio.StereoLayout, 16),
		"9 ch":      format(44100, audio.LayoutFromMask(9, 0), 16),
		"no ch":     format(44100, nil, 16),
		"repeated":  format(44100, audio.Layout{audio.FrontLeft, audio.FrontLeft}, 16),
		"wide":      format(44100, audio.Layout{audio.FrontLeft, audio.WideFrontLeft}, 16),
	} {
		if _, err := enc.NewEncoder(ctx, f, media.EncodeOptions{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := enc.NewEncoder(ctx, ok, media.EncodeOptions{Frames: 1 << 36, FramesKnown: true}); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("count of 2^36: %v", err)
	}
	if _, err := enc.NewEncoder(ctx, ok, media.EncodeOptions{Frames: 1<<36 - 1, FramesKnown: true}); err != nil {
		t.Errorf("largest count: %v", err)
	}
	//nolint:staticcheck // A nil context is the case under test.
	if _, err := enc.NewEncoder(nil, ok, media.EncodeOptions{}); !errors.Is(err, audio.ErrNilContext) {
		t.Errorf("nil context: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := enc.NewEncoder(canceled, ok, media.EncodeOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context: %v", err)
	}

	e, err := enc.NewEncoder(ctx, ok, media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	emit := func(media.Packet) error { return nil }
	if err := e.Encode(audio.Buffer[float32]{{1}, {1}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("float block: %v", err)
	}
	if err := e.Encode(audio.Buffer[int32]{{1}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("one channel: %v", err)
	}
	boom := errors.New("boom")
	if err := e.Encode(signal(ok, 5000), func(media.Packet) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("emit error: %v", err)
	}
	e2, _ := enc.NewEncoder(ctx, ok, media.EncodeOptions{})
	if err := e2.Flush(emit); err != nil {
		t.Fatal(err)
	}
	if err := e2.Encode(signal(ok, 10), emit); err == nil {
		t.Error("Encode after Flush succeeded")
	}
	if err := e2.Close(); err != nil {
		t.Error(err)
	}
}
