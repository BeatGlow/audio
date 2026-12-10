package audio_test

import (
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
)

func ExampleLayoutGains() {
	gains, err := audio.LayoutGains(audio.Surround51Layout, audio.StereoLayout)
	if err != nil {
		fmt.Println(err)
		return
	}

	// One row per output channel, one column per input channel.
	fmt.Printf("%-4s", "out")
	for _, channel := range audio.Surround51Layout {
		fmt.Printf(" %7s", channel)
	}
	fmt.Println()
	for i, row := range gains {
		fmt.Printf("%-4s", audio.StereoLayout[i])
		for _, gain := range row {
			fmt.Printf(" %7.4f", math.Round(gain*1e4)/1e4)
		}
		fmt.Println()
	}
	// Output:
	// out       FL      FR      FC     LFE      BL      BR
	// FL    0.4142  0.0000  0.2929  0.0000  0.2929  0.0000
	// FR    0.0000  0.4142  0.2929  0.0000  0.0000  0.2929
}

func ExampleCanConvertLayout() {
	reordered := audio.Layout{
		audio.FrontRight,
		audio.FrontLeft,
		audio.FrontCenter,
		audio.Subwoofer,
		audio.BackRight,
		audio.BackLeft,
	}
	withHeight := append(slices.Clone(audio.Surround71Layout), audio.TopFrontLeft, audio.TopFrontRight)

	fmt.Println("5.1 to stereo:", audio.CanConvertLayout(audio.Surround51Layout, audio.StereoLayout))
	fmt.Println("5.1 reordered:", audio.CanConvertLayout(audio.Surround51Layout, reordered))
	fmt.Println("7.1 with height to stereo:", audio.CanConvertLayout(withHeight, audio.StereoLayout))
	// Output:
	// 5.1 to stereo: true
	// 5.1 reordered: true
	// 7.1 with height to stereo: false
}
