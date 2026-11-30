package flac_test

import (
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
)

func BenchmarkFLACEncode(b *testing.B) {
	const frames, sampleRate = 8*4096 + 113, 48000
	for _, container := range []struct {
		name string
		spec audio.EncoderSpec
		seek bool
	}{
		{name: "native", spec: flac.Native{}},
		{name: "native-seek", spec: flac.Native{}, seek: true},
		{name: "ogg", spec: flac.Ogg{}},
		{name: "matroska", spec: flac.Matroska{}},
	} {
		b.Run(container.name, func(b *testing.B) {
			for _, workload := range []struct {
				name            string
				depth, channels int
				noise           bool
			}{
				{name: "stereo16", depth: 16, channels: 2},
				{name: "stereo24", depth: 24, channels: 2},
				{name: "stereo32", depth: 32, channels: 2},
				{name: "surround24", depth: 24, channels: 6},
				{name: "noise32", depth: 32, channels: 2, noise: true},
			} {
				b.Run(workload.name, func(b *testing.B) {
					format := audio.Format{
						RateHz:   sampleRate,
						Layout:   audio.LayoutFromMask(workload.channels, 0),
						Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: workload.depth},
					}
					pcm := make(audio.Buffer[int32], workload.channels)
					state := uint32(19)
					for channel := range pcm {
						pcm[channel] = make([]int32, frames)
						for i := range pcm[channel] {
							state = state*1664525 + 1013904223
							if workload.noise {
								pcm[channel][i] = int32(state)
								continue
							}
							time := float64(i) / sampleRate
							tone := 0.60*math.Sin(2*math.Pi*float64(107+23*channel)*time) +
								0.19*math.Sin(2*math.Pi*float64(593+57*channel)*time) +
								0.04*math.Sin(2*math.Pi*float64(829+29*channel)*time)
							dither := float64(int32(state)) / (1 << 39)
							pcm[channel][i] = int32((tone + dither) * float64(int64(1)<<(workload.depth-1)))
						}
					}
					b.SetBytes(int64(frames * workload.channels * ((workload.depth + 7) / 8)))
					b.ReportAllocs()
					var output benchmarkFLACSink
					for b.Loop() {
						dst := io.Discard
						if container.seek {
							output = benchmarkFLACSink{}
							dst = &output
						}
						encoder, err := audio.NewEncoder[int32](b.Context(), dst, container.spec, format, audio.WithEncodeFrameCount(frames))
						if err != nil {
							b.Fatal(err)
						}
						if n, err := encoder.WriteFrames(pcm); err != nil || n != frames {
							b.Fatalf("wrote %d of %d frames: %v", n, frames, err)
						}
						if err := encoder.Close(); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

// benchmarkFLACSink lets native encoding backpatch STREAMINFO without disk I/O.
type benchmarkFLACSink struct {
	offset, length int64
}

func (s *benchmarkFLACSink) Write(data []byte) (int, error) {
	s.offset += int64(len(data))
	s.length = max(s.length, s.offset)
	return len(data), nil
}

func (s *benchmarkFLACSink) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += s.offset
	case io.SeekEnd:
		offset += s.length
	}
	s.offset = offset
	return offset, nil
}
