package codecpcm

import (
	"fmt"
	"math/bits"

	"github.com/BeatGlow/audio/pcm"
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
	FrontLeftOfCenter  pcm.Channel = "front-left-of-center"
	FrontRightOfCenter pcm.Channel = "front-right-of-center"
	TopCenter          pcm.Channel = "top-center"
	TopFrontLeft       pcm.Channel = "top-front-left"
	TopFrontCenter     pcm.Channel = "top-front-center"
	TopFrontRight      pcm.Channel = "top-front-right"
	TopBackLeft        pcm.Channel = "top-back-left"
	TopBackCenter      pcm.Channel = "top-back-center"
	TopBackRight       pcm.Channel = "top-back-right"
)

// Layout reports the ordered speaker positions for a WAVE speaker mask,
// falling back to the conventional layout shared by FLAC and unmasked WAVE.
func Layout(channels int, mask uint32) pcm.ChannelLayout {
	if bits.OnesCount32(mask) != channels {
		if channels == 1 {
			return pcm.ChannelLayout{pcm.Mono}
		}
		masks := [...]uint32{0, 0, 0x003, 0x007, 0x033, 0x037, 0x03f, 0x70f, 0x63f}
		if channels < len(masks) {
			mask = masks[channels]
		}
	}
	positions := [...]pcm.Channel{
		pcm.FrontLeft, pcm.FrontRight, pcm.FrontCenter, pcm.LFE,
		pcm.BackLeft, pcm.BackRight, FrontLeftOfCenter, FrontRightOfCenter,
		pcm.BackCenter, pcm.SideLeft, pcm.SideRight, TopCenter,
		TopFrontLeft, TopFrontCenter, TopFrontRight, TopBackLeft, TopBackCenter, TopBackRight,
	}
	layout := make(pcm.ChannelLayout, channels)
	if bits.OnesCount32(mask) != channels {
		for i := range layout {
			layout[i] = pcm.Channel(fmt.Sprintf("channel-%d", i+1))
		}
		return layout
	}
	for i := range layout {
		position := bits.TrailingZeros32(mask)
		mask &^= 1 << position
		if position < len(positions) {
			layout[i] = positions[position]
		} else {
			layout[i] = pcm.Channel(fmt.Sprintf("speaker-bit-%d", position))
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
