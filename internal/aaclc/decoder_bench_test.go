package aaclc_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/m4a"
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
			packets := readLCFixture(b, stream.file)
			decoder, err := aaclc.NewDecoder(stream.rate, stream.config)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()

			next := 0
			for b.Loop() {
				packet := packets[next]
				if _, err := decoder.Decode(packet); err != nil {
					b.Fatal(err)
				}
				next++
				if next == len(packets) {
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
	packets := readLCFixture(b, "aac-lc-stereo-44100.m4a")
	decoder, err := aaclc.NewDecoder(44100, 2)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	next := 0
	for b.Loop() {
		packet := packets[next]
		hasSBR, err := decoder.ProbeSBR(packet)
		if err != nil || hasSBR {
			b.Fatalf("ProbeSBR: got %t, %v", hasSBR, err)
		}
		next++
		if next == len(packets) {
			next = 0
		}
	}
}

func readLCFixture(b *testing.B, file string) [][]byte {
	b.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", file))
	if err != nil {
		b.Fatal(err)
	}
	_, packets := readPackets(b, data)
	if len(packets) == 0 {
		b.Fatal("fixture contains no AAC access units")
	}
	return packets
}

// readPackets returns the codec configuration and the access units of the
// first audio track in an MP4 file.
func readPackets(tb testing.TB, data []byte) ([]byte, [][]byte) {
	tb.Helper()
	rd, err := m4a.NewReader(bytes.NewReader(data), m4a.WithAudioTrack(0))
	if err != nil {
		tb.Fatal(err)
	}
	var packets [][]byte
	buf := make([]byte, 1<<16)
	for {
		n, err := rd.ReadFrameInto(buf)
		if errors.Is(err, io.ErrShortBuffer) {
			buf = make([]byte, n)
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			tb.Fatal(err)
		}
		packets = append(packets, bytes.Clone(buf[:n]))
	}
	return rd.Info().Config, packets
}
