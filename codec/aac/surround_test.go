package aac_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/aac"
)

// This clip plays one speaker at a time for 160 ms, in WAVE order.
// Measure the middle half of each section to avoid AAC window overlap at its edges.
const aacSurroundFramesPerSpeaker = 7680

func TestAACLC51MP4KeepsEachSpeakerInItsOwnPlane(t *testing.T) {
	data := readAACSurroundFixture(t)
	decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(data))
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

func readAACSurroundFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/aac-lc-51.m4a")
	if err != nil {
		t.Fatal(err)
	}
	return data
}
