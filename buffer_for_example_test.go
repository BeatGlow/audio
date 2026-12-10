package audio_test

import (
	"fmt"

	"github.com/BeatGlow/audio"
)

// discard is a sink that drops its input.
type discard struct {
	format audio.Format
}

func (d discard) PCMFormat() audio.Format { return d.format }

func (d discard) WriteFrames(src audio.Buffer[float32]) (int, error) {
	return src.Frames(), nil
}

// hinted is a discard sink that prefers blocks of 1024 frames.
type hinted struct {
	discard
}

func (hinted) PreferredBlockFrames() int { return 1024 }

func ExampleBufferFor() {
	format := audio.Format{
		RateHz:   48000,
		Layout:   audio.Surround51Layout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}

	plain := audio.BufferFor[float32](discard{format})
	fmt.Println("default:", plain.Channels(), "planes,", plain.Frames(), "frames each")

	// A sink that implements audio.BlockSizeHint sets the block size.
	buf := audio.BufferFor[float32](hinted{discard{format}})
	fmt.Println("hinted:", buf.Channels(), "planes,", buf.Frames(), "frames each")
	// Output:
	// default: 6 planes, 256 frames each
	// hinted: 6 planes, 1024 frames each
}
