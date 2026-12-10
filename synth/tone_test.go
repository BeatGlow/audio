package synth_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

func TestToneCanSeekToTheSamePhaseAsContinuousPCM(t *testing.T) {
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		},
	}
	tone, err := synth.NewTone[int32](format, 441, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	continuous := make([]int32, 960)
	if _, err := tone.ReadFrames(audio.Buffer[int32]{continuous}); err != nil {
		t.Fatal(err)
	}
	at, err := tone.SeekTime(10 * time.Millisecond)
	if err != nil || at != 10*time.Millisecond {
		t.Fatalf("seek landed at %v, %v", at, err)
	}
	rewound := make([]int32, 480)
	if _, err := tone.ReadFrames(audio.Buffer[int32]{rewound}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(continuous[480:], rewound) || rewound[1] == rewound[2] {
		t.Fatal("seek did not reproduce the continuous nonconstant tone")
	}
}

// A seek to any frame, past what was rendered, continues the tone as an
// uninterrupted render would: sample n is 2^23 * 0.5 * sin(2 pi 441 n /
// 48000), rounded, within one code for the 64-bit phase step.
func TestToneSeekFrameMatchesContinuousRender(t *testing.T) {
	format := audio.Format{RateHz: 48000, Layout: audio.Layout{audio.Mono}, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	continuous, err := synth.NewTone[int32](format, 441, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]int32, 2000)
	if _, err := continuous.ReadFrames(audio.Buffer[int32]{want}); err != nil {
		t.Fatal(err)
	}
	seeked, err := synth.NewTone[int32](format, 441, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seeked.ReadFrames(audio.Buffer[int32]{make([]int32, 100)}); err != nil {
		t.Fatal(err)
	}
	const at = 1733
	if err := seeked.SeekFrame(at); err != nil {
		t.Fatal(err)
	}
	got := make([]int32, len(want)-at)
	if _, err := seeked.ReadFrames(audio.Buffer[int32]{got}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want[at:]) {
		t.Fatal("seek did not reproduce the continuous render")
	}
	for i, v := range got {
		n := float64(at + i)
		exact := math.Round(math.Ldexp(0.5, 23) * math.Sin(2*math.Pi*441*n/48000))
		if math.Abs(float64(v)-exact) > 1 {
			t.Fatalf("frame %d is %d, want %.0f", at+i, v, exact)
		}
	}
}
