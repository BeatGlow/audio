package codecpcm

import (
	"fmt"
	"math/bits"

	"github.com/BeatGlow/audio"
)

// Block contains the borrowed planes for one chunk of decoded PCM. Exactly one
// field is populated according to the decoder's PCM format. Integer samples
// are right-justified, with their sign or unsigned code points preserved.
type Block struct {
	Int32   [][]int32
	Float32 [][]float32
	Float64 [][]float64
}

// Frames reports the number of frames in the block.
func (b Block) Frames() int {
	switch {
	case len(b.Int32) != 0:
		return len(b.Int32[0])
	case len(b.Float32) != 0:
		return len(b.Float32[0])
	case len(b.Float64) != 0:
		return len(b.Float64[0])
	default:
		return 0
	}
}

const (
	FrontLeftOfCenter  audio.Channel = "front-left-of-center"
	FrontRightOfCenter audio.Channel = "front-right-of-center"
	TopCenter          audio.Channel = "top-center"
	TopFrontLeft       audio.Channel = "top-front-left"
	TopFrontCenter     audio.Channel = "top-front-center"
	TopFrontRight      audio.Channel = "top-front-right"
	TopBackLeft        audio.Channel = "top-back-left"
	TopBackCenter      audio.Channel = "top-back-center"
	TopBackRight       audio.Channel = "top-back-right"
)

// Layout reports the ordered speaker positions for a WAVE speaker mask,
// falling back to the conventional layout shared by FLAC and unmasked WAVE.
func Layout(channels int, mask uint32) audio.Layout {
	if bits.OnesCount32(mask) != channels {
		if channels == 1 {
			return audio.Layout{audio.Mono}
		}
		masks := [...]uint32{0, 0, 0x003, 0x007, 0x033, 0x037, 0x03f, 0x70f, 0x63f}
		if channels < len(masks) {
			mask = masks[channels]
		}
	}
	positions := [...]audio.Channel{
		audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.LFE,
		audio.BackLeft, audio.BackRight, FrontLeftOfCenter, FrontRightOfCenter,
		audio.BackCenter, audio.SideLeft, audio.SideRight, TopCenter,
		TopFrontLeft, TopFrontCenter, TopFrontRight, TopBackLeft, TopBackCenter, TopBackRight,
	}
	layout := make(audio.Layout, channels)
	if bits.OnesCount32(mask) != channels {
		for i := range layout {
			layout[i] = audio.Channel(fmt.Sprintf("channel-%d", i+1))
		}
		return layout
	}
	for i := range layout {
		position := bits.TrailingZeros32(mask)
		mask &^= 1 << position
		if position < len(positions) {
			layout[i] = positions[position]
		} else {
			layout[i] = audio.Channel(fmt.Sprintf("speaker-bit-%d", position))
		}
	}
	return layout
}

// Planes views a reused planar allocation as equal-length channel slices.
func Planes[T int32 | float32 | float64](planes [][]T, samples []T, frames, stride int) [][]T {
	for channel := range planes {
		start := channel * stride
		end := start + frames
		planes[channel] = samples[start:end:end]
	}
	return planes
}
