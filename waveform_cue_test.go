package audio_test

import (
	"bytes"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
)

func TestWaveFormCUEUsesOnlyTheTracksSectorsInItsReferencedFLAC(t *testing.T) {
	library := fstest.MapFS{
		"album/disc.cue": {Data: []byte("\ufeff" + `REM DATE 2026
FILE "audio/side one.flac" WAVE
  TRACK 01 AUDIO
    INDEX 00 00:00:00
    INDEX 01 00:00:01
  TRACK 02 AUDIO
    INDEX 00 00:00:02
    INDEX 01 00:00:03
FILE "audio/side two.FLAC" WAVE
  TRACK 03 AUDIO
    INDEX 01 00:00:00
`)},
		"album/audio/side one.flac": {Data: cueTestFLAC(t, []int32{0, 8192, 24576, -16384})},
		"album/audio/side two.FLAC": {Data: cueTestFLAC(t, []int32{-4096, -4096})},
	}
	for _, tc := range []struct {
		track       int
		first, last float32
	}{
		{1, 0.25, 0.75},
		{2, 0.5, 0.5},
		{3, 0.125, 0.125},
	} {
		points, err := audio.WaveFormCUE(t.Context(), library, "album/disc.cue", tc.track)
		if err != nil || len(points) != audio.WaveformPoints {
			t.Fatalf("track %d returned %d waveform points: %v", tc.track, len(points), err)
		}
		if points[0] != [2]float32{tc.first, tc.first} || points[len(points)-1] != [2]float32{tc.last, tc.last} {
			t.Fatalf("track %d has endpoint peaks %v and %v", tc.track, points[0], points[len(points)-1])
		}
	}
}

func TestWaveFormCUERejectsMissingOrOutOfOrderTrackBounds(t *testing.T) {
	library := fstest.MapFS{
		"bad.cue": {Data: []byte(`FILE "side.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:02
  TRACK 02 AUDIO
    INDEX 01 00:00:01
`)},
	}
	points, err := audio.WaveFormCUE(t.Context(), library, "bad.cue", 1)
	if len(points) != 0 || !errors.Is(err, audio.ErrCUETrack) {
		t.Fatalf("invalid bounds returned %d points and %v", len(points), err)
	}
}

func cueTestFLAC(t *testing.T, amplitudes []int32) []byte {
	t.Helper()
	const rate, sector = 44100, 588
	const block = 2 * sector
	var encoded bytes.Buffer
	encoder, err := flac.NewEncoder(&encoded, &meta.StreamInfo{
		BlockSizeMin: block, BlockSizeMax: block, SampleRate: rate,
		NChannels: 1, BitsPerSample: 16, NSamples: uint64(len(amplitudes) * sector),
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(amplitudes); i += 2 {
		samples := make([]int32, block)
		for j := range samples {
			samples[j] = amplitudes[i+j/sector]
		}
		if err := encoder.WriteFrame(&frame.Frame{
			Channels: frame.ChannelsMono, BlockSize: block, SampleRate: rate, BitsPerSample: 16,
			Subframes: []*frame.Subframe{{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: samples, NSamples: len(samples)}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}
