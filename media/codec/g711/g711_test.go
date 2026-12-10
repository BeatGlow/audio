package g711_test

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/g711"
)

type variant struct {
	id       media.CodecID
	expand   func(byte) int32
	compress func(int32) byte
}

var variants = []variant{
	{g711.ALaw.ID(), g711.DecodeALaw, g711.EncodeALaw},
	{g711.MuLaw.ID(), g711.DecodeMuLaw, g711.EncodeMuLaw},
}

func fakeG711(id media.CodecID, channels, packetFrames int, payload []byte) []byte {
	return fakeFile(fakeHeader{
		codec: id, channels: channels, rate: 8000,
		encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		packet:   packetFrames * channels, unit: channels, unitFrames: 1,
	}, payload)
}

func allCodes() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func TestRegistered(t *testing.T) {
	for _, v := range variants {
		c, ok := media.LookupCodec(v.id)
		if !ok {
			t.Fatalf("%s is not registered", v.id)
		}
		_, dec := c.(media.DecodeCodec)
		_, enc := c.(media.EncodeCodec)
		if !dec || !enc {
			t.Errorf("%s decode %v encode %v", v.id, dec, enc)
		}
	}
}

func TestDecodeEveryCodeMatchesKernel(t *testing.T) {
	for _, v := range variants {
		r := newReader[int32](t, fakeG711(v.id, 1, 64, allCodes()))
		got := drain[int32](t, r)
		if got.Frames() != 256 {
			t.Fatalf("%s: %d frames", v.id, got.Frames())
		}
		for code, sample := range got[0] {
			if want := v.expand(byte(code)); sample != want {
				t.Fatalf("%s code %#x = %d, kernel %d", v.id, code, sample, want)
			}
		}
		if f := r.PCMFormat(); f.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
			t.Errorf("%s decodes to %+v", v.id, f.Encoding)
		}
	}
}

func TestEncodeMatchesKernels(t *testing.T) {
	const frames = 70001
	for _, v := range variants {
		for _, channels := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%dch", v.id, channels), func(t *testing.T) {
				format := audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(channels, 0),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
				input := make(audio.Buffer[int32], channels)
				for ch := range input {
					input[ch] = make([]int32, frames)
					for i := range input[ch] {
						// Every 16-bit value, in a different order per channel.
						input[ch][i] = int32(int16(uint32(i*(2*ch+1)*40503) >> 0))
					}
				}
				write := func(sink audio.Sink[int32]) {
					for off := 0; off < frames; off += 2000 {
						end := min(off+2000, frames)
						view := make(audio.Buffer[int32], channels)
						for ch := range view {
							view[ch] = input[ch][off:end]
						}
						if _, err := sink.WriteFrames(view); err != nil {
							t.Fatal(err)
						}
					}
				}
				codec, _ := media.LookupCodec(v.id)
				w, err := media.NewWriter[int32](ctx, io.Discard, fakeContainer{}, codec.(media.EncodeCodec), format, media.WithFrameCount(frames))
				if err != nil {
					t.Fatal(err)
				}
				write(w)
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				// The payload also equals the kernel applied to each sample.
				var want []byte
				for i := range frames {
					for ch := range channels {
						want = append(want, v.compress(input[ch][i]))
					}
				}
				if !bytes.Equal(lastMux.payload(), want) {
					t.Fatal("payload differs from the G.711 kernel")
				}
				var pts int64
				for i, p := range lastMux.packets {
					if p.pts != pts || int(p.duration)*channels != len(p.data) ||
						i < len(lastMux.packets)-1 && p.duration != lastMux.packets[0].duration {
						t.Fatalf("packet %d: pts %d duration %d bytes %d", i, p.pts, p.duration, len(p.data))
					}
					pts += p.duration
				}
				if pts != frames || lastMux.last.Frames != frames || lastMux.stream.Frames != frames {
					t.Fatalf("frames: packets %d, stream %d then %d", pts, lastMux.stream.Frames, lastMux.last.Frames)
				}
			})
		}
	}
}

func TestEncodeRoundTripsThroughDecoder(t *testing.T) {
	for _, v := range variants {
		codec, _ := media.LookupCodec(v.id)
		format := audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(2, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
		enc, err := codec.(media.EncodeCodec).NewEncoder(ctx, format, media.EncodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		dec, err := codec.(media.DecodeCodec).NewDecoder(ctx, enc.Stream())
		if err != nil {
			t.Fatal(err)
		}
		input := audio.Buffer[int32]{make([]int32, 9000), make([]int32, 9000)}
		for i := range input[0] {
			input[0][i], input[1][i] = int32(int16(i*7)), int32(int16(-i*5))
		}
		got := audio.Buffer[int32]{nil, nil}
		emit := func(p media.Packet) error {
			return dec.Decode(p, func(b audio.Block) error {
				blk := b.(audio.Buffer[int32])
				for ch := range blk {
					got[ch] = append(got[ch], blk[ch]...)
				}
				return nil
			})
		}
		if err := enc.Encode(input, emit); err != nil {
			t.Fatal(err)
		}
		if err := enc.Flush(emit); err != nil {
			t.Fatal(err)
		}
		for ch := range input {
			if len(got[ch]) != len(input[ch]) {
				t.Fatalf("%s: %d frames back, want %d", v.id, len(got[ch]), len(input[ch]))
			}
			for i, s := range got[ch] {
				// Compression is lossy, so require the kernel's own answer.
				if want := v.expand(v.compress(input[ch][i])); s != want {
					t.Fatalf("%s ch %d frame %d = %d, want %d", v.id, ch, i, s, want)
				}
			}
		}
	}
}

func TestRejects(t *testing.T) {
	codec, _ := media.LookupCodec(g711.ALaw.ID())
	f24 := audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(1, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	if _, err := codec.(media.EncodeCodec).NewEncoder(ctx, f24, media.EncodeOptions{}); err == nil {
		t.Error("24-bit input accepted")
	}
	d, err := codec.(media.DecodeCodec).NewDecoder(ctx, media.Stream{Format: audio.Format{RateHz: 8000, Layout: audio.LayoutFromMask(2, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(media.Packet{Data: make([]byte, 3)}, func(audio.Block) error { return nil }); err == nil {
		t.Error("partial frame accepted")
	}
}
