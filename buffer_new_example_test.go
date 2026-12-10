package audio_test

import (
	"fmt"

	"github.com/BeatGlow/audio"
)

func ExampleNewBuffer() {
	b := audio.NewBuffer[int16](2, 4)
	b[0][0], b[1][0] = 1, 2

	// A plane cannot grow into its neighbor: append reallocates.
	b[0] = append(b[0], 9)

	fmt.Println(b.Channels(), b.Frames(), b[1][0])
	// Output: 2 4 2
}
