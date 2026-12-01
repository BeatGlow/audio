package heaac_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/BeatGlow/audio/codec/aac/config"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/heaac"
)

// BenchmarkDecodeHEAAC measures playback decoding on the same fixtures used
// by the independent PCM checks in waveform.
func BenchmarkDecodeHEAAC(b *testing.B) {
	for _, name := range []string{"he-v1-stereo", "he-v1-downsampled", "he-v2-edited"} {
		b.Run(name, func(b *testing.B) {
			data, err := os.ReadFile("../../testdata/mp4-aac-" + name + ".m4a")
			if err != nil {
				b.Fatal(err)
			}
			track, err := mp4.FindAACTrack(b.Context(), bytes.NewReader(data))
			if err != nil {
				b.Fatal(err)
			}
			asc, err := config.ParseASC(track.Config)
			if err != nil {
				b.Fatal(err)
			}
			if asc.AllowsImplicitPS() {
				asc.PS = 1
			}
			packets := make([][]byte, 0, len(track.Samples))
			var size int64
			for _, sample := range track.Samples {
				packets = append(packets, data[sample.Offset:sample.Offset+uint64(sample.Size)])
				size += int64(sample.Size)
			}

			b.SetBytes(size)
			b.ReportAllocs()
			for b.Loop() {
				d, err := heaac.NewDecoder(asc)
				if err != nil {
					b.Fatal(err)
				}
				for _, packet := range packets {
					if _, err := d.Decode(packet); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
