package alac

import "github.com/BeatGlow/audio"

const maxChannels = 8

const (
	elementMono = 0
	elementPair = 1
	elementLFE  = 3
	elementData = 4
	elementFill = 6
	elementEnd  = 7
)

// Channel order in the packet, expressed as indices into the PCM layout.
// Apple documents these orders in ALACMagicCookieDescription.txt.
var streamOrder = [maxChannels][maxChannels]int{
	{0},
	{0, 1},
	{2, 0, 1},
	{2, 0, 1, 3},
	{2, 0, 1, 3, 4},
	{2, 0, 1, 4, 5, 3},
	{2, 0, 1, 4, 5, 6, 3},
	{2, 6, 7, 0, 1, 4, 5, 3},
}

var packetElements = [maxChannels][]uint8{
	{elementMono},
	{elementPair},
	{elementMono, elementPair},
	{elementMono, elementPair, elementMono},
	{elementMono, elementPair, elementPair},
	{elementMono, elementPair, elementPair, elementLFE},
	{elementMono, elementPair, elementPair, elementMono, elementLFE},
	{elementMono, elementPair, elementPair, elementPair, elementLFE},
}

func elementChannels(kind uint64) int {
	if kind == elementPair {
		return 2
	}
	return 1
}

// PCMLayout gives the decoder's plane order for an ALAC channel count.
func PCMLayout(channels int) audio.Layout {
	layout := audio.LayoutFromMask(channels, 0)
	switch channels {
	case 4:
		layout[2], layout[3] = audio.FrontCenter, audio.BackCenter
	case 7:
		layout[4], layout[5], layout[6] = audio.SideLeft, audio.SideRight, audio.BackCenter
	case 8:
		layout[4], layout[5] = audio.SideLeft, audio.SideRight
		layout[6], layout[7] = audio.FrontLeftOfCenter, audio.FrontRightOfCenter
	}
	return layout
}

// ChannelLayoutTag is the Apple layout identifier for the encoded order.
func ChannelLayoutTag(channels int) uint32 {
	layoutIDs := [...]uint32{100, 101, 113, 116, 120, 124, 142, 127}
	return layoutIDs[channels-1]<<16 | uint32(channels)
}
