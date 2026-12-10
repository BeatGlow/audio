package pcm

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The tests compare the decoder and encoder, including their vector kernels
// when the build has them, with a direct per-sample reference.

var kernelFrames = []int{0, 1, 2, 3, 5, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 100, 257, 1000, 4099}

func intCodecs() []codec {
	var out []codec
	for _, c := range codecs {
		if c.kind != audio.FloatPCM {
			out = append(out, c)
		}
	}
	return out
}

func testFormat(c codec, channels, bits int) audio.Format {
	return audio.Format{
		RateHz:   48000,
		Layout:   audio.LayoutFromMask(channels, 0),
		Encoding: audio.Encoding{Kind: c.kind, Bits: bits},
	}
}

// depths lists the valid bit depths to test for a storage width.
func depths(c codec) []int {
	full := c.width * 8
	if c.width == 1 {
		return []int{8}
	}
	return []int{full, full - 4, full - 8 + 1}
}

func refUnpack(c codec, channels, frames int, src []byte, shift uint) [][]int32 {
	out := make([][]int32, channels)
	for ch := range out {
		out[ch] = make([]int32, frames)
		for i := range frames {
			at := (i*channels + ch) * c.width
			var u uint32
			for k := range c.width {
				b := uint32(src[at+k])
				if c.big {
					u = u<<8 | b
				} else {
					u |= b << (8 * k)
				}
			}
			var v int32
			if c.kind == audio.UnsignedPCM {
				v = int32(u)
			} else {
				v = int32(u<<(32-8*c.width)) >> (32 - 8*c.width)
			}
			if c.kind == audio.SignedPCM {
				v >>= shift
			}
			out[ch][i] = v
		}
	}
	return out
}

func refPack(c codec, planes [][]int32, shift uint) []byte {
	channels, frames := len(planes), len(planes[0])
	out := make([]byte, frames*channels*c.width)
	for i := range frames {
		for ch := range channels {
			u := uint32(planes[ch][i]) << shift
			at := (i*channels + ch) * c.width
			for k := range c.width {
				if c.big {
					out[at+c.width-1-k] = byte(u >> (8 * k))
				} else {
					out[at+k] = byte(u >> (8 * k))
				}
			}
		}
	}
	return out
}

func TestDecodeMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, c := range intCodecs() {
		for _, bits := range depths(c) {
			for channels := 1; channels <= 8; channels++ {
				dec, err := c.NewDecoder(context.Background(), media.Stream{Codec: c.id, Format: testFormat(c, channels, bits)})
				if err != nil {
					t.Fatal(err)
				}
				shift := uint(c.width*8 - bits)
				for _, frames := range kernelFrames {
					name := fmt.Sprintf("%s/%dbit/%dch/%d", c.id, bits, channels, frames)
					src := make([]byte, frames*channels*c.width)
					for i := range src {
						src[i] = byte(rng.UintN(256))
					}
					want := refUnpack(c, channels, frames, src, shift)
					calls := 0
					err := dec.Decode(media.Packet{Data: src}, func(b audio.Block) error {
						calls++
						got := b.(audio.Buffer[int32])
						for ch := range want {
							for i := range want[ch] {
								if got[ch][i] != want[ch][i] {
									t.Fatalf("%s: channel %d sample %d: got %d, want %d", name, ch, i, got[ch][i], want[ch][i])
								}
							}
						}
						return nil
					})
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					if wantCalls := min(frames, 1); calls != wantCalls {
						t.Fatalf("%s: %d emits, want %d", name, calls, wantCalls)
					}
				}
			}
		}
	}
}

func TestEncodeMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	for _, c := range intCodecs() {
		for _, bits := range depths(c) {
			for channels := 1; channels <= 8; channels++ {
				shift := uint(c.width*8 - bits)
				for _, frames := range kernelFrames {
					if frames == 0 {
						continue
					}
					name := fmt.Sprintf("%s/%dbit/%dch/%d", c.id, bits, channels, frames)
					planes := make([][]int32, channels)
					for ch := range planes {
						planes[ch] = make([]int32, frames)
						for i := range planes[ch] {
							v := int32(rng.Uint32())
							if c.kind == audio.UnsignedPCM {
								v = int32(rng.Uint32() >> (32 - bits))
							} else {
								v >>= 32 - bits
							}
							planes[ch][i] = v
						}
					}
					enc, err := c.NewEncoder(context.Background(), testFormat(c, channels, bits), media.EncodeOptions{})
					if err != nil {
						t.Fatal(err)
					}
					var got []byte
					emit := func(p media.Packet) error { got = append(got, p.Data...); return nil }
					// Feed in uneven pieces so packets and blocks do not line up.
					for off := 0; off < frames; {
						n := min(frames-off, 1+rng.IntN(1500))
						var block audio.Block
						if c.kind == audio.UnsignedPCM {
							b := make(audio.Buffer[uint32], channels)
							for ch := range b {
								b[ch] = make([]uint32, n)
								for i := range b[ch] {
									b[ch][i] = uint32(planes[ch][off+i])
								}
							}
							block = b
						} else {
							b := make(audio.Buffer[int32], channels)
							for ch := range b {
								b[ch] = planes[ch][off : off+n]
							}
							block = b
						}
						if err := enc.Encode(block, emit); err != nil {
							t.Fatalf("%s: %v", name, err)
						}
						off += n
					}
					if err := enc.Flush(emit); err != nil {
						t.Fatal(err)
					}
					want := refPack(c, planes, shift)
					if string(got) != string(want) {
						for i := range want {
							if i >= len(got) || got[i] != want[i] {
								t.Fatalf("%s: byte %d differs (got %d bytes, want %d)", name, i, len(got), len(want))
							}
						}
						t.Fatalf("%s: got %d bytes, want %d", name, len(got), len(want))
					}
				}
			}
		}
	}
}
