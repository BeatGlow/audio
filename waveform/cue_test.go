package waveform_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"

	_ "github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/waveform"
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
		{
			1,
			0.25,
			0.75,
		},
		{
			2,
			0.5,
			0.5,
		},
		{
			3,
			0.125,
			0.125,
		},
	} {
		var ctx context.Context
		points, err := waveform.WaveFormCUE(ctx, library, "album/disc.cue", tc.track, waveform.Options{})
		if err != nil || len(points) != waveform.DefaultPoints {
			t.Fatalf("track %d returned %d waveform points: %v", tc.track, len(points), err)
		}
		if points[0] != [2]float32{tc.first, tc.first} || points[len(points)-1] != [2]float32{tc.last, tc.last} {
			t.Fatalf("track %d has endpoint peaks %v and %v", tc.track, points[0], points[len(points)-1])
		}
	}
}

func TestWaveFormsCUESwitchesFLACBetweenPregapAndTrackStart(t *testing.T) {
	library := fstest.MapFS{
		"disc.cue": {Data: []byte(`FILE "one.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    INDEX 00 00:00:01
FILE "two.flac" WAVE
    INDEX 01 00:00:01
`)},
		"one.flac": {Data: cueTestFLAC(t, []int32{4096, 8192})},
		"two.flac": {Data: cueTestFLAC(t, []int32{30000, 16384, 20000, 24576})},
	}
	var ctx context.Context
	waveforms, err := waveform.WaveFormsCUE(ctx, library, "disc.cue", waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]float32{{0.125, 0.25}, {0.5, 0.75}} {
		points := waveforms[i+1]
		if len(points) != waveform.DefaultPoints {
			t.Fatalf("track %d returned %d waveform points", i+1, len(points))
		}
		first, last := points[0], points[len(points)-1]
		if first != [2]float32{want[0], want[0]} || last != [2]float32{want[1], want[1]} {
			t.Fatalf("track %d has endpoint peaks %v and %v, want %v", i+1, first, last, want)
		}
	}
}

func TestWaveFormCUEOpensUTF8FLACNameFromWindows1252Sheet(t *testing.T) {
	library := fstest.MapFS{
		"disc.cue":           {Data: []byte("FILE \"artist\x92s disc.flac\" WAVE\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n")},
		"artist’s disc.flac": {Data: cueTestFLAC(t, []int32{4096, 8192})},
	}
	points, err := waveform.WaveFormCUE(t.Context(), library, "disc.cue", 1, waveform.Options{})
	if err != nil || len(points) != waveform.DefaultPoints {
		t.Fatalf("legacy sheet returned %d points: %v", len(points), err)
	}
	if points[0] != [2]float32{0.125, 0.125} || points[len(points)-1] != [2]float32{0.25, 0.25} {
		t.Fatalf(
			"legacy sheet measured the wrong samples: got %v through %v",
			points[0],
			points[len(points)-1],
		)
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
	points, err := waveform.WaveFormCUE(t.Context(), library, "bad.cue", 1, waveform.Options{})
	if len(points) != 0 || !errors.Is(err, waveform.ErrCUETrack) {
		t.Fatalf("invalid bounds returned %d points and %v", len(points), err)
	}
}

func TestWaveFormsCUEMatchesSingleTracksWithOneOpenPerFLAC(t *testing.T) {
	sideOne := []int32{
		30000, 1000, 2000, 3000, 4000, -5000, -6000, 30000, 30000, -9000,
		10000, 11000, 12000, 13000, 14000, 15000, 16000, 17000, 18000, 19000,
	}
	sideTwo := []int32{30000, 100, 200, 300, 400, 500}
	library := fstest.MapFS{
		"disc.cue": {Data: []byte(`FILE "side one.flac" WAVE
  TRACK 01 AUDIO
    INDEX 00 00:00:00
    INDEX 01 00:00:01
  TRACK 02 AUDIO
    INDEX 01 00:00:05
  TRACK 03 MODE1/2352
    INDEX 01 00:00:07
  TRACK 04 AUDIO
    INDEX 01 00:00:09
FILE "side two.flac" WAVE
  TRACK 05 AUDIO
    INDEX 01 00:00:01
  TRACK 06 AUDIO
    INDEX 00 00:00:02
    INDEX 01 00:00:03
`)},
		"side one.flac": {Data: cueTestFLAC(t, sideOne)},
		"side two.flac": {Data: cueTestFLAC(t, sideTwo)},
	}
	input := countingCUEFS{
		FS:    library,
		opens: make(map[string]int),
	}
	batch, err := waveform.WaveFormsCUE(t.Context(), input, "disc.cue", waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch) != 5 {
		t.Fatalf("batch returned %d waveforms, want exactly five AUDIO tracks", len(batch))
	}
	if _, ok := batch[3]; ok {
		t.Fatal("batch returned a waveform for the data track")
	}
	for _, name := range []string{"disc.cue", "side one.flac", "side two.flac"} {
		if input.opens[name] != 1 {
			t.Fatalf("batch opened %s %d times, want once", name, input.opens[name])
		}
	}
	for _, tc := range []struct {
		track, firstPeak, lastPeak int
	}{
		{
			1,
			1000,
			4000,
		},
		{
			2,
			5000,
			6000,
		},
		{
			4,
			9000,
			19000,
		},
		{
			5,
			100,
			200,
		},
		{
			6,
			300,
			500,
		},
	} {
		points := batch[tc.track]
		single, err := waveform.WaveFormCUE(t.Context(), library, "disc.cue", tc.track, waveform.Options{})
		if err != nil || !slices.Equal(points, single) || len(points) != waveform.DefaultPoints {
			t.Fatalf("batch track %d differs from the single waveform or is incomplete: %v", tc.track, err)
		}
		first, last := float32(tc.firstPeak)/32768, float32(tc.lastPeak)/32768
		if points[0] != [2]float32{first, first} || points[len(points)-1] != [2]float32{last, last} {
			t.Fatalf(
				"track %d measured outside its range, with endpoints %v and %v",
				tc.track,
				points[0],
				points[len(points)-1],
			)
		}
	}
}

func TestWaveFormsCUEReturnsAnErrorForInvalidTrackRangesAndFormat(t *testing.T) {
	for _, tc := range []struct {
		name, file, nextIndex string
		want                  error
	}{
		{
			"range exceeds FLAC",
			"side.flac",
			"00:00:03",
			io.ErrUnexpectedEOF,
		},
		{
			"range is reversed",
			"side.flac",
			"00:00:00",
			waveform.ErrCUETrack,
		},
		{
			"non-FLAC reference",
			"side.wav",
			"00:00:02",
			waveform.ErrCUETrack,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			library := fstest.MapFS{
				"disc.cue": {Data: []byte("FILE " + tc.file + " WAVE\n" +
					"TRACK 01 AUDIO\nINDEX 01 00:00:01\n" +
					"TRACK 02 AUDIO\nINDEX 01 " + tc.nextIndex + "\n")},
				tc.file: {Data: cueTestFLAC(t, []int32{100, 200})},
			}
			points, err := waveform.WaveFormsCUE(t.Context(), library, "disc.cue", waveform.Options{})
			if points != nil || !errors.Is(err, tc.want) {
				t.Fatalf("batch returned %d tracks and %v, want %v", len(points), err, tc.want)
			}
			_, err = waveform.WaveFormCUE(t.Context(), library, "disc.cue", 1, waveform.Options{})
			if !errors.Is(err, tc.want) {
				t.Fatalf("single track error = %v, want %v", err, tc.want)
			}
		})
	}
}

type countingCUEFS struct {
	fs.FS
	opens map[string]int
}

func (r countingCUEFS) Open(name string) (fs.File, error) {
	r.opens[name]++
	return r.FS.Open(name)
}

func cueTestFLAC(t *testing.T, amplitudes []int32) []byte {
	t.Helper()
	const rate, sector = 44100, 588
	const block = 2 * sector
	var encoded bytes.Buffer
	encoder, err := flac.NewEncoder(&encoded, &meta.StreamInfo{
		BlockSizeMin:  block,
		BlockSizeMax:  block,
		SampleRate:    rate,
		NChannels:     1,
		BitsPerSample: 16,
		NSamples:      uint64(len(amplitudes) * sector),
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
			Channels:      frame.ChannelsMono,
			BlockSize:     block,
			SampleRate:    rate,
			BitsPerSample: 16,
			Subframes: []*frame.Subframe{{
				SubHeader: frame.SubHeader{Pred: frame.PredVerbatim},
				Samples:   samples,
				NSamples:  len(samples),
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func TestCUEWaveformsApplyOptionsToEveryTrack(t *testing.T) {
	library := fstest.MapFS{
		"disc.cue": {Data: []byte(`FILE "disc.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    INDEX 01 00:00:02
`)},
		"disc.flac": {Data: cueTestFLAC(t, []int32{4096, 4096, 24576, 24576})},
	}
	options := waveform.Options{
		Points:     8,
		SampleRate: 22050,
	}
	batch, err := waveform.WaveFormsCUE(t.Context(), library, "disc.cue", options)
	if err != nil {
		t.Fatal(err)
	}
	for i, level := range []float32{0.125, 0.75} {
		track := i + 1
		want := [2]float32{level, level}
		peaks := batch[track]
		if len(peaks) != options.Points || peaks[4] != want {
			t.Fatalf("track %d peaks = %v, want %d points around %v", track, peaks, options.Points, want)
		}
		single, err := waveform.WaveFormCUE(t.Context(), library, "disc.cue", track, options)
		if err != nil || !slices.Equal(single, peaks) {
			t.Fatalf("track %d standalone peaks = %v, error %v, batch peaks %v", track, single, err, peaks)
		}
	}
}
