package aac_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/aac"
	"github.com/BeatGlow/audio/waveform"
)

// This clip plays one speaker at a time for 160 ms, in WAVE order.
// Measure the middle half of each section to avoid AAC window overlap at its edges.
const aacSurroundFramesPerSpeaker = 7680

func TestAACLC51MP4KeepsEachSpeakerInItsOwnPlane(t *testing.T) {
	data := readAACSurroundFixture(t)
	decoder, err := audio.NewDecoderContext[float32](t.Context(), bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	want := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
			audio.FrontCenter,
			audio.Subwoofer,
			audio.BackLeft,
			audio.BackRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	if got := decoder.PCMFormat(); !got.Equal(want) {
		t.Fatalf("decoded PCM format = %+v, want %+v", got, want)
	}
	const wantFrames = 6 * aacSurroundFramesPerSpeaker
	counter, ok := decoder.(audio.FrameCounter)
	if !ok {
		t.Fatal("MP4 decoder does not report a frame count")
	}
	if count, known := counter.FrameCount(); !known || count != wantFrames {
		t.Fatalf("reported %d frames (known %t), want %d", count, known, wantFrames)
	}
	var peaks [6][6]float32
	var frames int
	for {
		block, err := decoder.NextBlock()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(block) != len(want.Layout) || block.Frames() == 0 {
			t.Fatalf("block has %d float planes and %d frames", len(block), block.Frames())
		}
		for c, plane := range block {
			for i, sample := range plane {
				section, position := (frames+i)/aacSurroundFramesPerSpeaker, (frames+i)%aacSurroundFramesPerSpeaker
				if section < len(peaks) && position >= aacSurroundFramesPerSpeaker/4 && position < 3*aacSurroundFramesPerSpeaker/4 {
					peaks[section][c] = max(peaks[section][c], float32(math.Abs(float64(sample))))
				}
			}
		}
		frames += block.Frames()
	}
	if frames != wantFrames {
		t.Fatalf("decoded %d frames, want %d after MP4 priming and tail trim", frames, wantFrames)
	}
	for section, channels := range peaks {
		for ch, peak := range channels {
			if (ch == section && (peak < 0.35 || peak > 0.65)) || (ch != section && peak > 0.01) {
				t.Fatalf(
					"section for %s produced unexpected peak %.3f in %s",
					want.Layout[section],
					peak,
					want.Layout[ch],
				)
			}
		}
	}
}

func TestWaveFormRoutesAACLC51MP4SpeakerPeaksToStereo(t *testing.T) {
	data := readAACSurroundFixture(t)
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

func readAACSurroundFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/aac-lc-51.m4a")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestWaveFormAACLC51MP4KeepsPCMWithLargeMovieMetadata(t *testing.T) {
	data := readAACSurroundFixture(t)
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
