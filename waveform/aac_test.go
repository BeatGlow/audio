package waveform_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	_ "github.com/BeatGlow/audio/codec/aac"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormRoutesAACLC51MP4SpeakerPeaksToStereo(t *testing.T) {
	data := readMediaFixture(t, "aac-lc-51.m4a")
	points, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != waveform.DefaultPoints {
		t.Fatalf("waveform has %d points, want %d", len(points), waveform.DefaultPoints)
	}
	for i, tc := range []struct {
		speaker string
		peak    [2]float32
	}{
		{
			"front left",
			[2]float32{0.5, 0},
		},
		{
			"front right",
			[2]float32{0, 0.5},
		},
		{
			"front center",
			[2]float32{0.354, 0.354},
		},
		{
			"LFE",
			[2]float32{0, 0},
		},
		{
			"back left",
			[2]float32{0.354, 0},
		},
		{
			"back right",
			[2]float32{0, 0.354},
		},
	} {
		t.Run(tc.speaker, func(t *testing.T) {
			start, end := (4*i+1)*len(points)/24, (4*i+3)*len(points)/24
			var peak [2]float32
			for _, point := range points[start:end] {
				peak[0], peak[1] = max(peak[0], point[0]), max(peak[1], point[1])
			}
			for side := range peak {
				tolerance := 0.065
				if tc.peak[side] == 0 {
					tolerance = 0.01
				}
				if math.Abs(float64(peak[side]-tc.peak[side])) > tolerance {
					t.Fatalf("stereo waveform peak = %v, want near %v", peak, tc.peak)
				}
			}
		})
	}
}

func TestWaveFormAACLC51MP4KeepsPCMWithLargeMovieMetadata(t *testing.T) {
	data := readMediaFixture(t, "aac-lc-51.m4a")
	want, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}

	// Move the movie box after mdat while keeping sample offsets intact.
	// A free child represents valid movie-level metadata above four MiB.
	moovStart := int(binary.BigEndian.Uint32(data[:4]))
	moovEnd := moovStart + int(binary.BigEndian.Uint32(data[moovStart:]))
	if string(data[moovStart+4:moovStart+8]) != "moov" {
		t.Fatal("fixture movie box is missing")
	}
	const extra = 6 << 20
	large := make([]byte, len(data)+moovEnd-moovStart+extra)
	copy(large, data)
	copy(large[moovStart+4:], "free")
	movie := large[len(data):]
	copy(movie, data[moovStart:moovEnd])
	binary.BigEndian.PutUint32(movie, uint32(len(movie)))
	free := movie[moovEnd-moovStart:]
	binary.BigEndian.PutUint32(free, extra)
	copy(free[4:], "free")

	got, err := waveform.WaveForm(t.Context(), bytes.NewReader(large), int64(len(large)), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatal("enlarging the MP4 metadata changed the decoded waveform")
	}
}
