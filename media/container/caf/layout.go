package caf

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio"
)

// The chan chunk holds a Core Audio AudioChannelLayout: a layout tag, a
// speaker bitmap, and a count of channel descriptions followed by that many
// descriptions of 20 bytes.
const (
	layoutHeader    = 12
	descriptionSize = 20
	tagDescriptions = 0       // kAudioChannelLayoutTag_UseChannelDescriptions
	tagBitmap       = 1 << 16 // kAudioChannelLayoutTag_UseChannelBitmap
	discreteLabel   = 1 << 16 // kAudioChannelLabel_Discrete_0
)

// Core Audio channel labels.
const (
	labelL, labelR, labelC, labelLFE     = 1, 2, 3, 4
	labelLs, labelRs, labelLc, labelRc   = 5, 6, 7, 8
	labelCs, labelLsd, labelRsd, labelTs = 9, 10, 11, 12
	labelRls, labelRrs                   = 33, 34
)

// labelChannels maps labels to speaker positions. Label 5 and 6 (left and
// right surround) are back speakers, as in the AIFF reader, unless the layout
// also has rear surround labels, which are the back pair and move them to
// the sides.
var labelChannels = map[uint32]audio.Channel{
	labelL: audio.FrontLeft, labelR: audio.FrontRight, labelC: audio.FrontCenter, labelLFE: audio.Subwoofer,
	labelLs: audio.BackLeft, labelRs: audio.BackRight, labelLc: audio.FrontLeftOfCenter, labelRc: audio.FrontRightOfCenter,
	labelCs: audio.BackCenter, labelLsd: audio.SideLeft, labelRsd: audio.SideRight, labelTs: audio.TopCenter,
	13: audio.TopFrontLeft, 14: audio.TopFrontCenter, 15: audio.TopFrontRight,
	16: audio.TopBackLeft, 17: audio.TopBackCenter, 18: audio.TopBackRight,
	labelRls: audio.BackLeft, labelRrs: audio.BackRight,
	35: audio.WideFrontLeft, 36: audio.WideFrontRight, 37: audio.SecondSubwoofer, 42: audio.Mono,
	49: audio.TopSideLeft, 51: audio.TopSideRight,
	57: audio.BottomFrontLeft, 58: audio.BottomFrontRight, 59: audio.BottomFrontCenter,
}

// channelLabel is the label written for a speaker.
var channelLabel = func() map[audio.Channel]uint32 {
	m := make(map[audio.Channel]uint32)
	for label, channel := range labelChannels {
		if label == labelRls || label == labelRrs {
			continue
		}
		if old, ok := m[channel]; !ok || label < old {
			m[channel] = label
		}
	}
	return m
}()

// layoutTags lists the layout tags the reader resolves, by tag number, with
// the labels in channel order. Names follow Core Audio's layout tags.
var layoutTags = map[uint32][]uint32{
	100: {42},
	101: {1, 2},
	108: {1, 2, 5, 6},
	113: {1, 2, 3},
	114: {3, 1, 2},
	115: {1, 2, 3, 9},
	116: {3, 1, 2, 9},
	117: {1, 2, 3, 5, 6},
	118: {1, 2, 5, 6, 3},
	119: {1, 3, 2, 5, 6},
	120: {3, 1, 2, 5, 6},
	121: {1, 2, 3, 4, 5, 6},
	122: {1, 2, 5, 6, 3, 4},
	123: {1, 3, 2, 5, 6, 4},
	124: {3, 1, 2, 5, 6, 4},
	125: {1, 2, 3, 4, 5, 6, 9},
	126: {1, 2, 3, 4, 5, 6, 7, 8},
	127: {3, 7, 8, 1, 2, 5, 6, 4},
	128: {1, 2, 3, 4, 5, 6, 33, 34},
	129: {1, 2, 5, 6, 3, 4, 7, 8},
	131: {1, 2, 9},
	132: {1, 2, 5, 6},
	133: {1, 2, 4},
	134: {1, 2, 4, 9},
	135: {1, 2, 4, 5, 6},
	136: {1, 2, 3, 4},
	137: {1, 2, 3, 4, 9},
	138: {1, 2, 5, 6, 4},
	139: {1, 2, 5, 6, 3, 9},
	140: {1, 2, 5, 6, 3, 33, 34},
	141: {3, 1, 2, 5, 6, 9},
	142: {3, 1, 2, 5, 6, 9, 4},
	143: {3, 1, 2, 5, 6, 33, 34},
	144: {3, 1, 2, 5, 6, 33, 34, 9},
	150: {1, 3, 2},
	151: {1, 3, 2, 9},
	152: {1, 3, 2, 4},
	185: {1, 2, 33, 34},
	186: {1, 2, 3, 33, 34},
	187: {1, 2, 3, 4, 33, 34},
	188: {1, 2, 3, 4, 9, 5, 6},
	189: {1, 2, 3, 4, 33, 34, 5, 6},
}

// preferredTags are tried first when a layout is written, so that the
// common layouts get the tag Apple's tools write for them.
var preferredTags = []uint32{100, 101, 133, 113, 108, 186, 187, 188, 189, 121, 124}

// resolveLabels turns labels into a layout, or nil when two labels name the
// same speaker or one has no speaker.
func resolveLabels(labels []uint32) audio.Layout {
	rear := slices.Contains(labels, labelRls) || slices.Contains(labels, labelRrs)
	layout := make(audio.Layout, len(labels))
	for i, label := range labels {
		channel, ok := labelChannels[label]
		switch {
		case label>>16 == discreteLabel>>16:
			channel, ok = audio.Channel("channel-"+strconv.Itoa(int(label&0xffff)+1)), true
		case rear && label == labelLs:
			channel = audio.SideLeft
		case rear && label == labelRs:
			channel = audio.SideRight
		}
		if !ok || slices.Contains(layout[:i], channel) {
			return nil
		}
		layout[i] = channel
	}
	return layout
}

// decodeLayout reads a chan chunk for a file of the given channel count. It
// returns nil for a missing, malformed or unknown layout.
func decodeLayout(data []byte, channels int) audio.Layout {
	if len(data) < layoutHeader || channels < 1 || channels > maxChannels {
		return nil
	}
	o := binary.BigEndian
	tag := o.Uint32(data)
	switch {
	case tag == tagBitmap:
		mask := o.Uint32(data[4:])
		if mask < 1<<18 && bits.OnesCount32(mask) == channels {
			return audio.LayoutFromMask(channels, mask)
		}
	case tag == tagDescriptions:
		count := o.Uint32(data[8:])
		if int(count) != channels || len(data) < layoutHeader+channels*descriptionSize {
			return nil
		}
		labels := make([]uint32, channels)
		for i := range labels {
			labels[i] = o.Uint32(data[layoutHeader+i*descriptionSize:])
		}
		return resolveLabels(labels)
	case int(tag&0xffff) == channels:
		if labels, ok := layoutTags[tag>>16]; ok && len(labels) == channels {
			return resolveLabels(labels)
		}
	}
	return nil
}

// encodeLayout returns the chan chunk body for a layout, or nil when the
// layout is mono or stereo, which a file without the chunk means.
func encodeLayout(layout audio.Layout) ([]byte, error) {
	if slices.Equal(layout, audio.MonoLayout) || slices.Equal(layout, audio.StereoLayout) {
		return nil, nil
	}
	o := binary.BigEndian
	for _, tag := range append(slices.Clone(preferredTags), sortedTags()...) {
		labels := layoutTags[tag]
		if len(labels) == len(layout) && slices.Equal(resolveLabels(labels), layout) {
			data := make([]byte, layoutHeader)
			o.PutUint32(data, tag<<16|uint32(len(layout)))
			return data, nil
		}
	}
	data := make([]byte, layoutHeader+descriptionSize*len(layout))
	o.PutUint32(data, tagDescriptions)
	o.PutUint32(data[8:], uint32(len(layout)))
	for i, channel := range layout {
		label, ok := channelLabel[channel]
		if !ok {
			index, found := strings.CutPrefix(string(channel), "channel-")
			id, err := strconv.ParseUint(index, 10, 17)
			if !found || err != nil || id == 0 || id > 65536 || index != strconv.FormatUint(id, 10) {
				return nil, fmt.Errorf("caf: %w: cannot describe channel %q", audio.ErrFormat, channel)
			}
			label = discreteLabel | uint32(id-1)
		}
		o.PutUint32(data[layoutHeader+i*descriptionSize:], label)
	}
	return data, nil
}

func sortedTags() []uint32 {
	tags := make([]uint32, 0, len(layoutTags))
	for tag := range layoutTags {
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	return tags
}
