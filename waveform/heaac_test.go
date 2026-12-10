package waveform_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestMatroskaAACProducesNativePCMAndWaveforms(t *testing.T) {
	stereo := audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
	}
	mono := audio.Layout{audio.Mono}
	for _, tc := range []struct {
		name     string
		rate     int
		frames   int
		layout   audio.Layout
		maxError float64
		rmsError float64
		asc      string
		replace  string
	}{
		{
			"he-v1-stereo",
			48000,
			18368,
			stereo,
			1e-5,
			2e-6,
			"",
			"",
		},
		{
			"he-v1-stereo",
			48000,
			18368,
			stereo,
			1e-5,
			2e-6,
			"131056e598",
			"2b11880000",
		},
		{
			"he-v2-stereo",
			44100,
			16320,
			stereo,
			3e-4,
			3e-5,
			"",
			"",
		},
		{
			"he-v2-stereo",
			44100,
			16320,
			stereo,
			3e-4,
			3e-5,
			"138856e5a54880",
			"eb8a0800000000",
		},
		{
			"he-v2-stereo",
			44100,
			16320,
			stereo,
			3e-4,
			3e-5,
			"138856e5a54880",
			"138856e5a00000",
		},
		{
			"he-v1-downsampled",
			22050,
			7104,
			mono,
			2e-5,
			3e-6,
			"",
			"",
		},
		{
			"lc-mono",
			44100,
			16384,
			mono,
			1e-6,
			2e-7,
			"",
			"",
		},
		{
			"lc-stereo",
			44100,
			16384,
			stereo,
			1e-6,
			2e-7,
			"",
			"",
		},
	} {
		name := tc.name
		if tc.replace != "" {
			name += "/ASC-" + tc.replace
		}
		t.Run(name, func(t *testing.T) {
			base := "../testdata/matroska-aac-" + tc.name
			data, err := os.ReadFile(base + ".mka")
			if err != nil {
				t.Fatal(err)
			}
			if tc.replace != "" {
				original, err := hex.DecodeString(tc.asc)
				if err != nil {
					t.Fatal(err)
				}
				replacement, err := hex.DecodeString(tc.replace)
				if err != nil || len(original) != len(replacement) || bytes.Count(data, original) != 1 {
					t.Fatalf("cannot replace fixture's AudioSpecificConfig %x with %x: %v", original, replacement, err)
				}
				// Rewrite only CodecPrivate without changing the container layout.
				data = bytes.Replace(data, original, replacement, 1)
			}
			ref, err := os.ReadFile(base + ".f32le")
			if err != nil {
				t.Fatal(err)
			}
			d, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			want := decodedFormat(tc.rate, tc.layout, audio.FloatPCM, 32)
			if got := d.PCMFormat(); !got.Equal(want) {
				t.Fatalf("format = %+v, want %+v", got, want)
			}

			// Cover separated windows across the stream so the comparison
			// depends on retained SBR, PS and core filterbank history.
			windows := [...]int{3072, 6144, 6912}
			const windowFrames = 128
			channels := len(tc.layout)
			if len(ref) != len(windows)*windowFrames*channels*4 {
				t.Fatalf("reference has %d bytes", len(ref))
			}
			var frames, checked int
			var maxError, squaredError float64
			for {
				block, err := d.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil || block.Frames() == 0 || len(block) != channels {
					t.Fatalf("decoded block has %d frames, %d planes: %v", block.Frames(), len(block), err)
				}
				for k, start := range windows {
					for frame := max(start, frames); frame < min(start+windowFrames, frames+block.Frames()); frame++ {
						for ch := range channels {
							index := ((k*windowFrames+frame-start)*channels + ch) * 4
							want := math.Float32frombits(binary.LittleEndian.Uint32(ref[index:]))
							diff := math.Abs(float64(block[ch][frame-frames]) - float64(want))
							maxError = max(maxError, diff)
							squaredError += diff * diff
							checked++
						}
					}
				}
				frames += block.Frames()
			}
			if frames != tc.frames || checked != len(ref)/4 {
				t.Fatalf(
					"decoded %d frames and checked %d samples, want %d and %d",
					frames,
					checked,
					tc.frames,
					len(ref)/4,
				)
			}
			rms := math.Sqrt(squaredError / float64(checked))
			if !(maxError <= tc.maxError && rms <= tc.rmsError) {
				t.Fatalf(
					"PCM vs FFmpeg maximum delta = %g and RMS = %g, want <= %g and %g",
					maxError,
					rms,
					tc.maxError,
					tc.rmsError,
				)
			}

			peaks, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil || len(peaks) != waveform.DefaultPoints {
				t.Fatalf("waveform returned %d points: %v", len(peaks), err)
			}
			var loudest [2]float32
			var different bool
			for _, peak := range peaks {
				loudest[0] = max(loudest[0], peak[0])
				loudest[1] = max(loudest[1], peak[1])
				different = different || peak[0] != peak[1]
			}
			if loudest[0] < 0.15 || loudest[1] < 0.15 || different != (channels == 2) {
				t.Fatalf("waveform peak = %v, distinct left and right = %v", loudest, different)
			}
		})
	}
}
