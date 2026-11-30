package aiff

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio"
)

const (
	// ChannelChunk contains a big-endian Core Audio AudioChannelLayout.
	ChannelChunk = "CHAN"
	// MaxChannels bounds the PCM and channel layout readers.
	MaxChannels = 32
	// MaxChannelChunkSize holds the largest supported array of descriptions.
	MaxChannelChunkSize = channelLayoutSize + MaxChannels*channelLabelSize

	channelLayoutSize  = 12
	channelLabelSize   = 20
	layoutDescriptions = 0
	layoutBitmap       = 1 << 16
	discreteLabel      = 1 << 16
)

// channelLabels maps Core Audio labels to the corresponding speaker positions.
var channelLabels = map[uint32]audio.Channel{
	1: audio.FrontLeft, 2: audio.FrontRight, 3: audio.FrontCenter, 4: audio.Subwoofer,
	5: audio.BackLeft, 6: audio.BackRight, 7: audio.FrontLeftOfCenter, 8: audio.FrontRightOfCenter,
	9: audio.BackCenter, 10: audio.SideLeft, 11: audio.SideRight, 12: audio.TopCenter,
	13: audio.TopFrontLeft, 14: audio.TopFrontCenter, 15: audio.TopFrontRight,
	16: audio.TopBackLeft, 17: audio.TopBackCenter, 18: audio.TopBackRight,
	35: audio.WideFrontLeft, 36: audio.WideFrontRight, 37: audio.SecondSubwoofer, 42: audio.Mono,
	49: audio.TopSideLeft, 51: audio.TopSideRight,
	57: audio.BottomFrontLeft, 58: audio.BottomFrontRight, 59: audio.BottomFrontCenter,
}

func encodeLayout(layout audio.Layout) ([]byte, error) {
	if slices.Equal(layout, audio.MonoLayout) || slices.Equal(layout, audio.StereoLayout) {
		return nil, nil
	}
	order := binary.BigEndian
	data := make([]byte, channelLayoutSize+channelLabelSize*len(layout))
	order.PutUint32(data[8:], uint32(len(layout)))
	for i, channel := range layout {
		label, ok := encodeChannelLabel(channel)
		if !ok {
			return nil, fmt.Errorf("%w: AIFF cannot describe channel %q", audio.ErrFormat, channel)
		}
		order.PutUint32(data[channelLayoutSize+i*channelLabelSize:], label)
	}
	return data, nil
}

func encodeChannelLabel(channel audio.Channel) (uint32, bool) {
	for label, position := range channelLabels {
		if position == channel {
			return label, true
		}
	}
	index, ok := strings.CutPrefix(string(channel), "channel-")
	if ok {
		id, err := strconv.ParseUint(index, 10, 17)
		if err == nil && id > 0 && id <= 65536 && index == strconv.FormatUint(id, 10) {
			return discreteLabel | uint32(id-1), true
		}
	}
	return 0, false
}

// DecodeLayout reads a CHAN payload using channel descriptions or a speaker
// bitmap. It returns nil for unavailable, malformed or unsupported layouts.
func DecodeLayout(data []byte, channels int) audio.Layout {
	if len(data) < channelLayoutSize || channels < 1 || channels > MaxChannels {
		return nil
	}
	order := binary.BigEndian
	switch order.Uint32(data) {
	case layoutBitmap:
		mask := order.Uint32(data[4:])
		if mask < 1<<18 && bits.OnesCount32(mask) == channels {
			return audio.LayoutFromMask(channels, mask)
		}
	case layoutDescriptions:
		if order.Uint32(data[8:]) != uint32(channels) || len(data) < channelLayoutSize+channels*channelLabelSize {
			return nil
		}
		layout := make(audio.Layout, 0, channels)
		for i := range channels {
			label := order.Uint32(data[channelLayoutSize+i*channelLabelSize:])
			channel := channelLabels[label]
			if label>>16 == discreteLabel>>16 {
				channel = audio.Channel(fmt.Sprintf("channel-%d", (label&0xffff)+1))
			}
			if channel == "" || slices.Contains(layout, channel) {
				return nil
			}
			layout = append(layout, channel)
		}
		return layout
	}
	return nil
}
