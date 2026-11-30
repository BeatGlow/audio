package aac_test

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/aac"
)

// BenchmarkMP4ImplicitHEAACOpen opens the same in-band SBR and PS streams
// exercised by the MP4 playback fixtures.
func BenchmarkMP4ImplicitHEAACOpen(b *testing.B) {
	for _, test := range []struct {
		name, file string
	}{
		{name: "progressive", file: "mp4-aac-he-v2-edited.m4a"},
		{name: "fragmented", file: "mp4-aac-he-v2-fragmented.mp4"},
	} {
		b.Run(test.name, func(b *testing.B) {
			data, err := os.ReadFile("../../testdata/" + test.file)
			if err != nil {
				b.Fatal(err)
			}
			explicit := []byte{0x13, 0x88, 0x56, 0xe5, 0xa5, 0x48, 0x80}
			implicit := []byte{0x13, 0x88, 0, 0, 0, 0, 0}
			if bytes.Count(data, explicit) != 1 {
				b.Fatal("expected one explicit AudioSpecificConfig in the fixture")
			}
			data = bytes.Replace(data, explicit, implicit, 1)
			b.ReportAllocs()
			for b.Loop() {
				decoder, err := audio.NewDecoder[int32](b.Context(), bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				if err := decoder.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkADTSPlayback measures the registered decoder on a continuous
// stereo stream built from the independently checked AAC-LC fixture.
func BenchmarkADTSPlayback(b *testing.B) {
	for _, test := range []struct {
		name, file string
		mp4        bool
	}{
		{name: "mono_silence", file: "aac-48000.adts"},
		{name: "stereo", file: "aac-lc-stereo-44100.m4a", mp4: true},
	} {
		b.Run(test.name, func(b *testing.B) {
			data, err := os.ReadFile("../../testdata/" + test.file)
			if err != nil {
				b.Fatal(err)
			}
			if test.mp4 {
				data = fixtureADTS(b, data)
			}
			stream := bytes.Repeat(data, 12)
			b.SetBytes(int64(len(stream)))
			b.ReportAllocs()
			for b.Loop() {
				decoder, err := audio.NewDecoder[int32](b.Context(), bytes.NewReader(stream))
				if err != nil {
					b.Fatal(err)
				}
				for {
					_, err := decoder.NextBlock()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				if err := decoder.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
