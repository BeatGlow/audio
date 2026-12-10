package aiff

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/BeatGlow/audio"
)

// Sizes of the Core Audio AudioChannelLayout header and one description.
// MaxChannels is the most channels a channel layout chunk describes.
const MaxChannels = 32

const (
	channelLayoutSize = 12
	channelLabelSize  = 20
	discreteLabel     = 1 << 16

	// ChannelChunk contains a big-endian Core Audio AudioChannelLayout.
	ChannelChunk = "CHAN"
	// MaxChannelChunkSize holds the largest supported array of descriptions.
	MaxChannelChunkSize = channelLayoutSize + MaxChannels*channelLabelSize

	layoutDescriptions = 0
	layoutBitmap       = 1 << 16
)

// labelOf maps channels to Core Audio labels, the reverse of channelLabels.
var labelOf = sync.OnceValue(func() map[audio.Channel]uint32 {
	labels := make(map[audio.Channel]uint32, len(channelLabels))
	for label, channel := range channelLabels {
		labels[channel] = label
	}
	return labels
})

// EncodeLayout returns the CHAN payload for a layout, or nil when mono or
// stereo needs none. Descriptions follow the layout order, which is also the
// stored plane order.
func EncodeLayout(layout audio.Layout) ([]byte, error) {
	if slices.Equal(layout, audio.MonoLayout) || slices.Equal(layout, audio.StereoLayout) {
		return nil, nil
	}
	data := make([]byte, channelLayoutSize+channelLabelSize*len(layout))
	binary.BigEndian.PutUint32(data[8:], uint32(len(layout)))
	for i, channel := range layout {
		label, ok := channelLabel(channel)
		if !ok {
			return nil, fmt.Errorf("aiff: %w: AIFF cannot describe channel %q", audio.ErrFormat, channel)
		}
		binary.BigEndian.PutUint32(data[channelLayoutSize+i*channelLabelSize:], label)
	}
	return data, nil
}

func channelLabel(channel audio.Channel) (uint32, bool) {
	if label, ok := labelOf()[channel]; ok {
		return label, true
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

// DefaultLayout is the layout a file without a CHAN chunk has.
func DefaultLayout(channels int) audio.Layout {
	if channels == 6 {
		return audio.Layout{
			audio.FrontLeft,
			audio.FrontLeftOfCenter,
			audio.FrontCenter,
			audio.FrontRight,
			audio.FrontRightOfCenter,
			audio.BackCenter,
		}
	}
	return audio.LayoutFromMask(channels, 0)
}
