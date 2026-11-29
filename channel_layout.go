package audio

import (
	"fmt"
	"math/bits"
)

const (
	FrontLeftOfCenter  Channel = "front-left-of-center"
	FrontRightOfCenter Channel = "front-right-of-center"
	TopCenter          Channel = "top-center"
	TopFrontLeft       Channel = "top-front-left"
	TopFrontCenter     Channel = "top-front-center"
	TopFrontRight      Channel = "top-front-right"
	TopBackLeft        Channel = "top-back-left"
	TopBackCenter      Channel = "top-back-center"
	TopBackRight       Channel = "top-back-right"
)

// LayoutFromMask reports the ordered speaker positions for a WAVE speaker mask,
// falling back to the conventional layout shared by FLAC and unmasked WAVE.
func LayoutFromMask(channels int, mask uint32) Layout {
	if bits.OnesCount32(mask) != channels {
		if channels == 1 {
			return Layout{Mono}
		}
		masks := [...]uint32{0, 0, 0x003, 0x007, 0x033, 0x037, 0x03f, 0x70f, 0x63f}
		if channels < len(masks) {
			mask = masks[channels]
		}
	}
	positions := [...]Channel{
		FrontLeft,
		FrontRight,
		FrontCenter,
		LFE,
		BackLeft,
		BackRight,
		FrontLeftOfCenter,
		FrontRightOfCenter,
		BackCenter,
		SideLeft,
		SideRight,
		TopCenter,
		TopFrontLeft,
		TopFrontCenter,
		TopFrontRight,
		TopBackLeft,
		TopBackCenter,
		TopBackRight,
	}
	layout := make(Layout, channels)
	if bits.OnesCount32(mask) != channels {
		for i := range layout {
			layout[i] = Channel(fmt.Sprintf("channel-%d", i+1))
		}
		return layout
	}
	for i := range layout {
		position := bits.TrailingZeros32(mask)
		mask &^= 1 << position
		if position < len(positions) {
			layout[i] = positions[position]
		} else {
			layout[i] = Channel(fmt.Sprintf("speaker-bit-%d", position))
		}
	}
	return layout
}
