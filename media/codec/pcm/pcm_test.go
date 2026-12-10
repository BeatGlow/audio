package pcm_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/pcm"
)

func init() { registerFake() }

var ctx = context.Background()

// ---- helpers ----

func randomBytes(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 7))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

type blockSource[T audio.Sample] interface {
	NextBlock() (audio.Buffer[T], error)
	PCMFormat() audio.Format
}

func newReader[T audio.Sample](t testing.TB, file []byte) media.Reader[T] {
	t.Helper()
	r, err := media.NewReader[T](ctx, bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func fakeFor(id media.CodecID, channels, depth int, kind audio.Kind, packetFrames int, payload []byte) []byte {
	width := 0
	for _, c := range []struct {
		id media.CodecID
		w  int
	}{{pcm.U8.ID(), 1}, {pcm.S8.ID(), 1}, {pcm.S16LE.ID(), 2}, {pcm.S16BE.ID(), 2}, {pcm.S24LE.ID(), 3}, {pcm.S24BE.ID(), 3},
		{pcm.S32LE.ID(), 4}, {pcm.S32BE.ID(), 4}, {pcm.F32LE.ID(), 4}, {pcm.F32BE.ID(), 4}, {pcm.F64LE.ID(), 8}, {pcm.F64BE.ID(), 8}} {
		if c.id == id {
			width = c.w
		}
	}
	frame := channels * width
	h := fakeHeader{
		codec: id, channels: channels, rate: 44100,
		encoding: audio.Encoding{Kind: kind, Bits: depth},
		packet:   packetFrames * frame, unit: frame, unitFrames: 1,
	}
	return fakeFile(h, payload)
}

func TestAllCodecsRegistered(t *testing.T) {
	ids := []media.CodecID{pcm.U8.ID(), pcm.S8.ID(), pcm.S16LE.ID(), pcm.S16BE.ID(), pcm.S24LE.ID(), pcm.S24BE.ID(),
		pcm.S32LE.ID(), pcm.S32BE.ID(), pcm.F32LE.ID(), pcm.F32BE.ID(), pcm.F64LE.ID(), pcm.F64BE.ID()}
	for _, id := range ids {
		c, ok := media.LookupCodec(id)
		if !ok {
			t.Fatalf("%s is not registered", id)
		}
		if _, ok := c.(media.DecodeCodec); !ok {
			t.Errorf("%s does not decode", id)
		}
		if _, ok := c.(media.EncodeCodec); !ok {
			t.Errorf("%s does not encode", id)
		}
	}
	if string(pcm.S16LE) != "pcm-s16le" || string(pcm.F64BE) != "pcm-f64be" {
		t.Error("codec IDs changed")
	}
}

func TestDecodeRejectsPartialFrame(t *testing.T) {
	c, _ := media.LookupCodec(pcm.S16LE.ID())
	d, err := c.(media.DecodeCodec).NewDecoder(ctx, media.Stream{
		Codec: pcm.S16LE.ID(),
		Format: audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(2, 0),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = d.Decode(media.Packet{Data: make([]byte, 6)}, func(audio.Block) error { return nil })
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("partial frame error = %v", err)
	}
}

func TestDecoderValidatesFormat(t *testing.T) {
	stereo := audio.LayoutFromMask(2, 0)
	for name, f := range map[string]audio.Format{
		"wrong kind":    {RateHz: 8000, Layout: stereo, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 16}},
		"too many bits": {RateHz: 8000, Layout: stereo, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}},
		"no layout":     {RateHz: 8000, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		"no rate":       {Layout: stereo, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
	} {
		c, _ := media.LookupCodec(pcm.S16LE.ID())
		if _, err := c.(media.DecodeCodec).NewDecoder(ctx, media.Stream{Format: f}); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, err := c.(media.EncodeCodec).NewEncoder(ctx, f, media.EncodeOptions{}); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s: encoder err = %v", name, err)
		}
	}
}

// ---- encoding ----

type encodeCase struct {
	id       media.CodecID
	kind     audio.Kind
	depth    int
	channels int
}

func encodeCases() []encodeCase {
	var cases []encodeCase
	add := func(id media.CodecID, kind audio.Kind, depth int, channels ...int) {
		for _, n := range channels {
			cases = append(cases, encodeCase{id, kind, depth, n})
		}
	}
	add(pcm.U8.ID(), audio.UnsignedPCM, 8, 1, 2)
	add(pcm.S8.ID(), audio.SignedPCM, 8, 1, 2)
	add(pcm.S16LE.ID(), audio.SignedPCM, 16, 1, 2, 3)
	add(pcm.S16LE.ID(), audio.SignedPCM, 12, 2)
	add(pcm.S24LE.ID(), audio.SignedPCM, 24, 1, 2, 4)
	add(pcm.S24LE.ID(), audio.SignedPCM, 20, 2)
	add(pcm.S32LE.ID(), audio.SignedPCM, 32, 1, 2)
	add(pcm.F32LE.ID(), audio.FloatPCM, 32, 2)
	add(pcm.F64LE.ID(), audio.FloatPCM, 64, 1)
	add(pcm.S16BE.ID(), audio.SignedPCM, 16, 1, 2, 3)
	add(pcm.S16BE.ID(), audio.SignedPCM, 12, 2)
	add(pcm.S24BE.ID(), audio.SignedPCM, 24, 1, 2)
	add(pcm.S24BE.ID(), audio.SignedPCM, 20, 2)
	add(pcm.S32BE.ID(), audio.SignedPCM, 32, 2)
	add(pcm.F32BE.ID(), audio.FloatPCM, 32, 2)
	add(pcm.F64BE.ID(), audio.FloatPCM, 64, 1)
	return cases
}

func randomPlanes[T audio.Sample](c encodeCase, frames int) audio.Buffer[T] {
	r := rand.New(rand.NewPCG(uint64(c.depth), uint64(c.channels)))
	out := make(audio.Buffer[T], c.channels)
	for ch := range out {
		out[ch] = make([]T, frames)
		for i := range out[ch] {
			switch c.kind {
			case audio.FloatPCM:
				out[ch][i] = T(r.Float64()*2 - 1)
			case audio.UnsignedPCM:
				out[ch][i] = T(r.Uint64N(1 << c.depth))
			default:
				out[ch][i] = T(int32(int64(r.Uint64N(1<<c.depth)) - 1<<(c.depth-1)))
			}
		}
	}
	return out
}

// encode writes input through the writer and returns the container mock that
// received the packets.
func encode[T audio.Sample](t *testing.T, c encodeCase, input audio.Buffer[T]) *fakeMux {
	t.Helper()
	format := audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(c.channels, 0),
		Encoding: audio.Encoding{Kind: c.kind, Bits: c.depth}}
	frames := input.Frames()
	codec, _ := media.LookupCodec(c.id)
	var out bytes.Buffer
	w, err := media.NewWriter[T](ctx, &out, fakeContainer{}, codec.(media.EncodeCodec), format, media.WithFrameCount(int64(frames)))
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < frames; {
		end := min(off+1500, frames)
		view := make(audio.Buffer[T], len(input))
		for ch := range input {
			view[ch] = input[ch][off:end]
		}
		n, err := w.WriteFrames(view)
		if err != nil {
			t.Fatal(err)
		}
		off += n
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return lastMux
}

func TestEncodePacketsCoverTheInput(t *testing.T) {
	const frames = 70001
	for _, c := range encodeCases() {
		t.Run(fmt.Sprintf("%s/%dch/%dbit", c.id, c.channels, c.depth), func(t *testing.T) {
			var mux *fakeMux
			switch {
			case c.kind == audio.FloatPCM && c.depth == 64:
				mux = encode(t, c, randomPlanes[float64](c, frames))
			case c.kind == audio.FloatPCM:
				mux = encode(t, c, randomPlanes[float32](c, frames))
			case c.kind == audio.UnsignedPCM:
				mux = encode(t, c, randomPlanes[uint32](c, frames))
			default:
				mux = encode(t, c, randomPlanes[int32](c, frames))
			}
			payload := mux.payload()
			if len(payload)%frames != 0 {
				t.Fatalf("payload of %d bytes is not a whole number of %d frames", len(payload), frames)
			}
			// Packets hold a fixed number of frames and cover the input.
			var pts int64
			for i, p := range mux.packets {
				if p.pts != pts {
					t.Fatalf("packet %d PTS = %d, want %d", i, p.pts, pts)
				}
				if i < len(mux.packets)-1 && p.duration != mux.packets[0].duration {
					t.Fatalf("packet %d holds %d frames, packet 0 holds %d", i, p.duration, mux.packets[0].duration)
				}
				if int(p.duration)*(len(payload)/frames) != len(p.data) {
					t.Fatalf("packet %d duration %d does not match %d bytes", i, p.duration, len(p.data))
				}
				pts += p.duration
			}
			if pts != frames {
				t.Fatalf("packets cover %d frames, want %d", pts, frames)
			}
			if mux.stream.Frames != frames || mux.last.Frames != frames {
				t.Fatalf("stream frames = %d then %d, want %d", mux.stream.Frames, mux.last.Frames, frames)
			}
			if mux.stream.Codec != c.id || len(mux.stream.Config) != 0 || mux.stream.TimeBase != 44100 {
				t.Fatalf("stream = %+v", mux.stream)
			}
		})
	}
}

func TestEncodeWithoutFrameCountReportsTotal(t *testing.T) {
	codec, _ := media.LookupCodec(pcm.S16LE.ID())
	format := audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(2, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	var out bytes.Buffer
	w, err := media.NewWriter[int32](ctx, &out, fakeContainer{}, codec.(media.EncodeCodec), format)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteFrames(audio.Buffer[int32]{make([]int32, 5), make([]int32, 5)}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if lastMux.stream.Frames != media.NoTime || lastMux.last.Frames != 5 {
		t.Fatalf("frames = %d then %d", lastMux.stream.Frames, lastMux.last.Frames)
	}
}

// ---- packet encoder to packet decoder ----

func TestEncodedPacketsDecodeToTheInput(t *testing.T) {
	for _, c := range encodeCases() {
		t.Run(fmt.Sprintf("%s/%dch/%dbit", c.id, c.channels, c.depth), func(t *testing.T) {
			switch {
			case c.kind == audio.FloatPCM && c.depth == 64:
				packetRoundTrip(t, c, randomPlanes[float64](c, 40000))
			case c.kind == audio.FloatPCM:
				packetRoundTrip(t, c, randomPlanes[float32](c, 40000))
			case c.kind == audio.UnsignedPCM:
				packetRoundTrip(t, c, randomPlanes[uint32](c, 40000))
			default:
				packetRoundTrip(t, c, randomPlanes[int32](c, 40000))
			}
		})
	}
}

func packetRoundTrip[T audio.Sample](t *testing.T, c encodeCase, input audio.Buffer[T]) {
	t.Helper()
	codec, _ := media.LookupCodec(c.id)
	format := audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(c.channels, 0),
		Encoding: audio.Encoding{Kind: c.kind, Bits: c.depth}}
	enc, err := codec.(media.EncodeCodec).NewEncoder(ctx, format, media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dec, err := codec.(media.DecodeCodec).NewDecoder(ctx, enc.Stream())
	if err != nil {
		t.Fatal(err)
	}
	if !dec.PCMFormat().Equal(format) {
		t.Fatalf("decoder format = %+v, want %+v", dec.PCMFormat(), format)
	}
	got := make(audio.Buffer[T], c.channels)
	emitBlock := func(b audio.Block) error {
		switch blk := b.(type) {
		case audio.Buffer[T]:
			for ch := range blk {
				got[ch] = append(got[ch], blk[ch]...)
			}
		case audio.Buffer[int32]:
			// Unsigned PCM decodes to int32 holding the unsigned value.
			for ch := range blk {
				for _, v := range blk[ch] {
					got[ch] = append(got[ch], T(v))
				}
			}
		default:
			t.Fatalf("unexpected block %T", b)
		}
		return nil
	}
	emit := func(p media.Packet) error { return dec.Decode(media.Packet{Data: p.Data}, emitBlock) }
	for off := 0; off < input.Frames(); off += 999 {
		end := min(off+999, input.Frames())
		view := make(audio.Buffer[T], c.channels)
		for ch := range view {
			view[ch] = input[ch][off:end]
		}
		if err := enc.Encode(view, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatal(err)
	}
	for ch := range input {
		if !slices.Equal(got[ch], input[ch]) {
			t.Fatalf("channel %d does not round trip", ch)
		}
	}
}

func TestEncoderRejectsWrongBlock(t *testing.T) {
	codec, _ := media.LookupCodec(pcm.S16LE.ID())
	format := audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(2, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	enc, err := codec.(media.EncodeCodec).NewEncoder(ctx, format, media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	emit := func(media.Packet) error { return nil }
	if err := enc.Encode(audio.Buffer[float32]{{0}, {0}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("float block err = %v", err)
	}
	if err := enc.Encode(audio.Buffer[int32]{{0}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("channel count err = %v", err)
	}
}

// ---- benchmarks: s16le stereo ----

const benchFrames = 1 << 18

func benchPayload() []byte { return randomBytes(benchFrames*4, 99) }

func BenchmarkDecodeS16LEStereoMediaReader(b *testing.B) {
	file := fakeFor(pcm.S16LE.ID(), 2, 16, audio.SignedPCM, 8192, benchPayload())
	b.SetBytes(benchFrames * 4)
	b.ReportAllocs()
	for b.Loop() {
		r := newReader[int32](b, file)
		drainCount(b, r)
		_ = r.Close()
	}
}

// BenchmarkDecodeS16LEStereoPacketDecoder measures the codec alone on 32 KiB
// packets.
func BenchmarkDecodeS16LEStereoPacketDecoder(b *testing.B) {
	payload := benchPayload()
	c, _ := media.LookupCodec(pcm.S16LE.ID())
	d, err := c.(media.DecodeCodec).NewDecoder(ctx, media.Stream{Format: audio.Format{
		RateHz: 44100, Layout: audio.LayoutFromMask(2, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}})
	if err != nil {
		b.Fatal(err)
	}
	sink := func(audio.Block) error { return nil }
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for b.Loop() {
		for at := 0; at < len(payload); at += 32 << 10 {
			if err := d.Decode(media.Packet{Data: payload[at:min(at+32<<10, len(payload))]}, sink); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkEncodeS16LEStereo(b *testing.B) {
	input := randomPlanes[int32](encodeCase{depth: 16, channels: 2, kind: audio.SignedPCM}, benchFrames)
	format := audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(2, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	b.Run("media-writer", func(b *testing.B) {
		codec, _ := media.LookupCodec(pcm.S16LE.ID())
		b.SetBytes(benchFrames * 4)
		b.ReportAllocs()
		for b.Loop() {
			w, err := media.NewWriter[int32](ctx, io.Discard, nullContainer{}, codec.(media.EncodeCodec), format, media.WithFrameCount(benchFrames))
			if err != nil {
				b.Fatal(err)
			}
			writeAll(b, w, input)
			if err := w.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("packet-encoder", func(b *testing.B) {
		codec, _ := media.LookupCodec(pcm.S16LE.ID())
		b.SetBytes(benchFrames * 4)
		b.ReportAllocs()
		for b.Loop() {
			enc, err := codec.(media.EncodeCodec).NewEncoder(ctx, format, media.EncodeOptions{})
			if err != nil {
				b.Fatal(err)
			}
			sink := func(media.Packet) error { return nil }
			for off := 0; off < benchFrames; off += 4096 {
				view := audio.Buffer[int32]{input[0][off : off+4096], input[1][off : off+4096]}
				if err := enc.Encode(view, sink); err != nil {
					b.Fatal(err)
				}
			}
			if err := enc.Flush(sink); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func writeAll[T audio.Sample](b *testing.B, sink audio.Sink[T], input audio.Buffer[T]) {
	b.Helper()
	for off := 0; off < input.Frames(); off += 4096 {
		view := make(audio.Buffer[T], len(input))
		for ch := range view {
			view[ch] = input[ch][off : off+4096]
		}
		if _, err := sink.WriteFrames(view); err != nil {
			b.Fatal(err)
		}
	}
}

func drainCount[T audio.Sample](b *testing.B, src blockSource[T]) {
	b.Helper()
	frames := 0
	for {
		blk, err := src.NextBlock()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			b.Fatal(err)
		}
		frames += blk.Frames()
	}
	if frames != benchFrames {
		b.Fatalf("decoded %d frames", frames)
	}
}

// nullContainer takes packets and drops them, so a benchmark measures the
// codec and the writer.
type nullContainer struct{ fakeContainer }

func (nullContainer) NewMuxer(context.Context, io.Writer, media.MuxOptions) (media.Muxer, error) {
	return nullMux{}, nil
}

type nullMux struct{}

func (nullMux) AddStream(media.Stream) (int, error) { return 0, nil }
func (nullMux) WritePacket(media.Packet) error      { return nil }
func (nullMux) Finish([]media.Stream) error         { return nil }
func (nullMux) Abort() error                        { return nil }
