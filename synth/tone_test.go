package synth_test

import (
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
