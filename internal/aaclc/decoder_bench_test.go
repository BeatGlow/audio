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
			data, samples := readLCFixture(b, stream.file)
			decoder, err := aaclc.NewDecoder(stream.rate, stream.config)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()

			next := 0
			for b.Loop() {
				sample := samples[next]
				packet := data[sample.Offset : sample.Offset+uint64(sample.Size)]
				if _, err := decoder.Decode(packet); err != nil {
					b.Fatal(err)
				}
				next++
				if next == len(samples) {
					next = 0
				}
			}
		})
	}
}

// BenchmarkNewDecoderLC measures the setup for the common stereo case.
func BenchmarkNewDecoderLC(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := aaclc.NewDecoder(44100, 2); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkProbeSBRLC walks a plain AAC stream to rule out in-band SBR.
func BenchmarkProbeSBRLC(b *testing.B) {
	data, samples := readLCFixture(b, "aac-lc-stereo-44100.m4a")
	decoder, err := aaclc.NewDecoder(44100, 2)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	next := 0
	for b.Loop() {
		sample := samples[next]
		packet := data[sample.Offset : sample.Offset+uint64(sample.Size)]
		hasSBR, err := decoder.ProbeSBR(packet)
		if err != nil || hasSBR {
			b.Fatalf("ProbeSBR: got %t, %v", hasSBR, err)
		}
		next++
		if next == len(samples) {
			next = 0
		}
	}
}

func readLCFixture(b *testing.B, file string) ([]byte, []mp4.SampleInfo) {
	b.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", file))
	if err != nil {
		b.Fatal(err)
	}
	track, err := mp4.FindAACTrack(b.Context(), bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	if len(track.Samples) == 0 {
		b.Fatal("fixture contains no AAC access units")
	}
	return data, track.Samples
}
