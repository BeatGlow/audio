package waveform_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio/codec/aac/adts"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/waveform"
)

func TestMP4HEAACProducesNativePCMAndWaveforms(t *testing.T) {
	for _, tc := range []struct {
		name, fixture string
		asc, replace  string
		signaledRate  int
		decodedRate   int
		frames        int
		distinct      bool
	}{
		{"sync-extension SBR", "he-v1-stereo.m4a", "", "", 48000, 48000, 18336, true},
		{"hierarchical SBR", "he-v1-stereo.m4a", "131056e598", "2b11880000", 48000, 48000, 18336, true},
		{"downsampled SBR", "he-v1-downsampled.m4a", "", "", 22050, 22050, 7090, false},
		{"explicit PS and edit", "he-v2-edited.m4a", "", "", 44100, 44100, 15047, true},
		{"implicit SBR and PS with edit", "he-v2-edited.m4a", "138856e5a54880", "13880000000000", 22050, 44100, 15047, true},
		{"fragmented PS", "he-v2-fragmented.mp4", "", "", 44100, 44100, 18415, true},
		{"fragmented implicit SBR and PS", "he-v2-fragmented.mp4", "138856e5a54880", "13880000000000", 22050, 44100, 18415, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := "../testdata/mp4-aac-" + tc.fixture
			data, err := os.ReadFile(base)
			if err != nil {
				t.Fatal(err)
			}
			if tc.replace != "" {
				asc, err := hex.DecodeString(tc.asc)
				if err != nil {
					t.Fatal(err)
				}
				replacement, err := hex.DecodeString(tc.replace)
				if err != nil || len(asc) != len(replacement) || bytes.Count(data, asc) != 1 {
					t.Fatalf("cannot replace the fixture's AudioSpecificConfig %x with %x: %v", asc, replacement, err)
				}
				data = bytes.Replace(data, asc, replacement, 1)
			}

			probe := codec.ReadSourceFormat(bytes.NewReader(data))
			if probe.Codec != adts.Identifier || probe.SampleRateHz != tc.signaledRate {
				t.Fatalf("source format = %+v, want AAC at %d Hz", probe, tc.signaledRate)
			}
			layout := audio.Layout{audio.FrontLeft, audio.FrontRight}
			ref, err := os.ReadFile(base[:len(base)-4] + ".f32le")
			if err != nil {
				t.Fatal(err)
			}
			checkMP4HEAACPCM(t, data, ref, decodedFormat(tc.decodedRate, layout, audio.FloatPCM, 32), tc.frames)

			peaks, err := waveform.WaveFormWithMatroskaPacketLimit(
				t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{}, 1<<20,
			)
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
			if loudest[0] < 0.15 || loudest[1] < 0.15 || different != tc.distinct {
				t.Fatalf("waveform peak = %v, distinct left and right = %v", loudest, different)
			}
		})
	}
}

func checkMP4HEAACPCM(t *testing.T, data, ref []byte, format audio.Format, frames int) {
	t.Helper()
	d, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if got := d.PCMFormat(); !got.Equal(format) {
		t.Fatalf("format = %+v, want %+v", got, format)
	}
	if n, ok := d.(audio.FrameCounter).FrameCount(); !ok || n != int64(frames) {
		t.Fatalf("declared frame count = %d (%v), want %d", n, ok, frames)
	}
	pcm := [2][]float32{make([]float32, 0, frames), make([]float32, 0, frames)}
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			break
		}
		if err != nil || len(block) != len(pcm) || block.Frames() == 0 {
			t.Fatalf("decoded block has %d frames, %d planes: %v", block.Frames(), len(block), err)
		}
		for ch := range pcm {
			pcm[ch] = append(pcm[ch], block[ch]...)
		}
	}
	if len(pcm[0]) != frames || len(pcm[1]) != frames {
		t.Fatalf("decoded %d left and %d right frames, want %d", len(pcm[0]), len(pcm[1]), frames)
	}

	// The first window checks edit alignment. Later windows also depend on
	// retained SBR, PS and core filterbank history.
	const windowFrames = 128
	windows := [...]int{0, 3072, frames - 256}
	if len(ref) != len(windows)*windowFrames*len(pcm)*4 {
		t.Fatalf("unexpected PCM reference size: %d", len(ref))
	}
	var maxError, squaredError float64
	for _, start := range windows {
		for i := start; i < start+windowFrames; i++ {
			for ch := range pcm {
				want := math.Float32frombits(binary.LittleEndian.Uint32(ref))
				ref = ref[4:]
				delta := math.Abs(float64(pcm[ch][i]) - float64(want))
				maxError = max(maxError, delta)
				squaredError += delta * delta
			}
		}
	}
	rms := math.Sqrt(squaredError / float64(len(windows)*windowFrames*len(pcm)))
	if !(maxError <= 3e-4 && rms <= 3e-5) {
		t.Fatalf("PCM vs FFmpeg maximum delta = %g and RMS = %g", maxError, rms)
	}
}
