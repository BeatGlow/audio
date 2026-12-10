package wma_test

import (
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/wma"
	"github.com/BeatGlow/audio/media"
)

func TestLosslessDecodeWithInitialPredictorTaps(t *testing.T) {
	for _, tc := range []struct {
		name         string
		scaling      int
		field        uint32
		firstSamples []int32
	}{
		{name: "positive", scaling: 12, field: 1, firstSamples: []int32{100, 100, 100, 100}},
		{name: "negative_at_full_width", scaling: 14, field: 3, firstSamples: []int32{100, -100, 100, -100}},
		{name: "ambiguous_negative", scaling: 12, field: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const packetBytes = 128
			config := make([]byte, 36)
			binary.LittleEndian.PutUint16(config, 0x0163)
			binary.LittleEndian.PutUint16(config[2:], 1)
			binary.LittleEndian.PutUint32(config[4:], 16000)
			binary.LittleEndian.PutUint16(config[12:], packetBytes)
			binary.LittleEndian.PutUint16(config[16:], 18)
			binary.LittleEndian.PutUint16(config[18:], 16)
			packet := make([]byte, packetBytes)
			offset := 0
			bits := func(n int, v uint32) {
				for i := n - 1; i >= 0; i-- {
					packet[offset/8] |= byte(v>>i&1) << (7 - offset%8)
					offset++
				}
			}
			bits(17, 0) // Packet sequence, flags and continuation.
			bits(2, 0)  // One tile and no frame trimming.
			bits(1, 1)  // The tile initializes the predictor.
			bits(4, 0)  // Golomb residuals, with optional predictors disabled.
			bits(1, 1)  // Initial CDLMS taps are present.
			bits(3, 0)  // One filter.
			bits(7, 0)  // Order eight.
			bits(4, uint32(tc.scaling))
			bits(3, 0) // One transmitted tap.
			bits(4, 0) // Two bits per transmitted tap.
			bits(2, tc.field)
			bits(11, 0)   // Mean shift zero and quantization step one.
			bits(3, 2)    // Coded mono tile, no zero-bit padding.
			bits(17, 0)   // No short residuals and mean zero.
			bits(16, 100) // Literal first sample. The remaining residuals are zero.

			decoder, err := wma.OpenLossless(config)
			if err != nil {
				t.Fatal(err)
			}
			var samples []int32
			emit := func(pcm audio.Buffer[int32]) error { samples = append(samples, pcm[0]...); return nil }
			if err := decoder.Decode(packet, emit); err != nil {
				t.Fatal(err)
			}
			err = decoder.Drain(emit)
			if tc.firstSamples == nil {
				if !errors.Is(err, media.ErrUnsupported) || len(samples) != 0 {
					t.Fatalf("got %d samples and error %v", len(samples), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(samples) != 512 || !slices.Equal(samples[:len(tc.firstSamples)], tc.firstSamples) {
				t.Fatalf("expected %d PCM samples beginning %v, got %d beginning %v", 512, tc.firstSamples, len(samples), samples[:min(len(samples), 4)])
			}
		})
	}
}
