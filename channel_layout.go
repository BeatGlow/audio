package audio

import (
	"fmt"
	"math/bits"
)

// Channel identifies a plane's speaker position or a caller-defined discrete channel.
type Channel string

const (
	Mono        Channel = "M"
	FrontLeft   Channel = "FL"
	FrontRight  Channel = "FR"
	FrontCenter Channel = "FC"

	// Subwoofer is the low-frequency effects channel position.
	Subwoofer Channel = "LFE"
	// LFE is the low-frequency effects name for the Subwoofer position.
	LFE Channel = Subwoofer

	BackLeft           Channel = "BL"
	BackRight          Channel = "BR"
	FrontLeftOfCenter  Channel = "FLC"
	FrontRightOfCenter Channel = "FRC"
	BackCenter         Channel = "BC"
	SideLeft           Channel = "SL"
	SideRight          Channel = "SR"
	TopCenter          Channel = "TC"
	TopFrontLeft       Channel = "TFL"
	TopFrontCenter     Channel = "TFC"
	TopFrontRight      Channel = "TFR"
	TopBackLeft        Channel = "TBL"
	TopBackCenter      Channel = "TBC"
	TopBackRight       Channel = "TBR"
)

// Layout lists channel positions in plane order.
type Layout []Channel

// Common layouts are listed in plane order. Treat them as read-only.
var (
	// MonoLayout carries one monaural channel.
	MonoLayout = Layout{Mono}
	// StereoLayout carries front left and front right.
	StereoLayout = Layout{
		FrontLeft,
		FrontRight,
	}
	// StereoSubwooferLayout carries 2.1 audio in left, right, LFE order.
	StereoSubwooferLayout = Layout{
		FrontLeft,
		FrontRight,
		Subwoofer,
	}
	// Surround51Layout carries 5.1 audio with a back speaker pair.
	Surround51Layout = Layout{
		FrontLeft,
		FrontRight,
		FrontCenter,
		Subwoofer,
		BackLeft,
		BackRight,
	}
	// Surround71Layout carries 7.1 audio with both back and side speaker pairs.
	Surround71Layout = Layout{
		FrontLeft,
		FrontRight,
		FrontCenter,
		Subwoofer,
		BackLeft,
		BackRight,
		SideLeft,
		SideRight,
	}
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
