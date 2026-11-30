package audio

import (
	"fmt"
	"math/bits"
	"slices"
)

// Channel identifies a plane's speaker position or a caller-defined discrete channel.
type Channel string

const (
	Mono               Channel = "M"    // Monaural channel.
	FrontLeft          Channel = "FL"   // Front left.
	FrontRight         Channel = "FR"   // Front right.
	FrontCenter        Channel = "FC"   // Front center.
	Subwoofer          Channel = "LFE"  // Low-frequency effects (LFE).
	BackLeft           Channel = "BL"   // Back left.
	BackRight          Channel = "BR"   // Back right.
	FrontLeftOfCenter  Channel = "FLC"  // Between front left and center.
	FrontRightOfCenter Channel = "FRC"  // Between front right and center.
	BackCenter         Channel = "BC"   // Back center.
	SideLeft           Channel = "SL"   // Side left.
	SideRight          Channel = "SR"   // Side right.
	TopCenter          Channel = "TC"   // Overhead center.
	TopFrontLeft       Channel = "TFL"  // Overhead front left.
	TopFrontCenter     Channel = "TFC"  // Overhead front center.
	TopFrontRight      Channel = "TFR"  // Overhead front right.
	TopBackLeft        Channel = "TBL"  // Overhead back left.
	TopBackCenter      Channel = "TBC"  // Overhead back center.
	TopBackRight       Channel = "TBR"  // Overhead back right.
	WideFrontLeft      Channel = "WFL"  // Front left at 60 degrees azimuth.
	WideFrontRight     Channel = "WFR"  // Front right at 60 degrees azimuth.
	TopSideLeft        Channel = "TSL"  // Overhead side left.
	TopSideRight       Channel = "TSR"  // Overhead side right.
	BottomFrontLeft    Channel = "BFL"  // Below the listener, front left.
	BottomFrontCenter  Channel = "BFC"  // Below the listener, front center.
	BottomFrontRight   Channel = "BFR"  // Below the listener, front right.
	SecondSubwoofer    Channel = "LFE2" // Second low-frequency effects channel.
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

var waveSpeakerPositions = [...]Channel{
	FrontLeft,
	FrontRight,
	FrontCenter,
	Subwoofer,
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
		if position < len(waveSpeakerPositions) {
			layout[i] = waveSpeakerPositions[position]
		} else {
			layout[i] = Channel(fmt.Sprintf("speaker-bit-%d", position))
		}
	}
	return layout
}

// MaskFromLayout reports the WAVE speaker mask for distinct, named speaker
// positions. The mask identifies the speakers. LayoutFromMask gives their
// order in the file.
func MaskFromLayout(layout Layout) (uint32, bool) {
	var mask uint32
	for _, channel := range layout {
		position := slices.Index(waveSpeakerPositions[:], channel)
		if position < 0 {
			return 0, false
		}
		mask |= 1 << position
	}
	if mask == 0 || bits.OnesCount32(mask) != len(layout) {
		return 0, false
	}
	return mask, true
}
