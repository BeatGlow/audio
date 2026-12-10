package tta_test

import (
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/tta"
)

// benchFixtures are the fixtures with whole frames of music-like signals.
var benchFixtures = []string{"stereo-16-92161", "stereo-24-50155", "six-24-30000", "mono-16-46081", "mono-24-noise", "stereo-u8-3001"}

func BenchmarkDecode(b *testing.B) {
	for _, name := range benchFixtures {
		for _, f := range loadFixtures(b) {
			if f.name != name {
				continue
			}
			b.Run(name, func(b *testing.B) {
				dec, err := tta.Codec{}.NewDecoder(b.Context(), media.Stream{Codec: tta.ID, Config: f.config})
				if err != nil {
					b.Fatal(err)
				}
				defer func() { _ = dec.Close() }()
				full := int64(f.header.FrameSamples())
				var samples int64
				b.ReportAllocs()
				for b.Loop() {
					var pts int64
					samples = 0
					for _, frame := range f.frames {
						err := dec.Decode(media.Packet{Data: frame, PTS: pts, Duration: media.NoTime}, func(blk audio.Block) error {
							samples += int64(blk.Frames()) * int64(f.header.Channels)
							return nil
						})
						if err != nil {
							b.Fatal(err)
						}
						pts += full
					}
				}
				b.SetBytes(samples * int64(f.header.Bits/8))
				b.ReportMetric(float64(samples)*float64(b.N)/b.Elapsed().Seconds()/1e6, "Msamples/s")
			})
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	for _, name := range benchFixtures {
		for _, f := range loadFixtures(b) {
			if f.name != name {
				continue
			}
			pcm := decodeAll(b, f)
			format := audio.Format{
				RateHz:   f.header.Rate,
				Layout:   tta.Layout(f.header.Channels),
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: f.header.Bits},
			}
			b.Run(name, func(b *testing.B) {
				emit := func(media.Packet) error { return nil }
				b.ReportAllocs()
				for b.Loop() {
					enc, err := tta.Codec{}.NewEncoder(b.Context(), format, media.EncodeOptions{})
					if err != nil {
						b.Fatal(err)
					}
					if err := enc.Encode(pcm, emit); err != nil {
						b.Fatal(err)
					}
					if err := enc.Flush(emit); err != nil {
						b.Fatal(err)
					}
				}
				samples := int64(pcm.Frames()) * int64(f.header.Channels)
				b.SetBytes(samples * int64(f.header.Bits/8))
				b.ReportMetric(float64(samples)*float64(b.N)/b.Elapsed().Seconds()/1e6, "Msamples/s")
			})
		}
	}
}
