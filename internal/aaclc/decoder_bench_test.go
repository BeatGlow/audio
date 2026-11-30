package aaclc_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/alac/mp4"
)

func BenchmarkDecodeLC(b *testing.B) {
	for _, stream := range []struct {
		name, file   string
		rate, config int
	}{
		{name: "mono_48000", file: "aac-48000-progressive.m4a", rate: 48000, config: 1},
		{name: "stereo_44100", file: "aac-lc-stereo-44100.m4a", rate: 44100, config: 2},
		{name: "surround_48000", file: "aac-lc-51.m4a", rate: 48000, config: 6},
	} {
		b.Run(stream.name, func(b *testing.B) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", stream.file))
			if err != nil {
				b.Fatal(err)
			}
			track, err := mp4.FindAACTrack(b.Context(), bytes.NewReader(data))
			if err != nil {
				b.Fatal(err)
			}
			decoder, err := aaclc.NewDecoder(stream.rate, stream.config)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()

			next := 0
			for b.Loop() {
				sample := track.Samples[next]
				packet := data[sample.Offset : sample.Offset+uint64(sample.Size)]
				if _, err := decoder.Decode(packet); err != nil {
					b.Fatal(err)
				}
				next++
				if next == len(track.Samples) {
					next = 0
				}
			}
		})
	}
}
