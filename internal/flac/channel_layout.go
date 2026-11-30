package flac

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/tagdata"
)

const (
	// ChannelMaskTag describes the speaker-assigned prefix of the FLAC planes.
	ChannelMaskTag = "WAVEFORMATEXTENSIBLE_CHANNEL_MASK"

	// ChannelLayoutTag holds a JSON array of the original plane labels in order.
	// It applies when the channel mask leaves one or more planes unassigned.
	ChannelLayoutTag = "BEATGLOW_CHANNEL_LAYOUT"
)

// FileChannelLayout orders WAVE speaker positions first in mask order and keeps
// the relative order of unassigned channels. The mask can be zero for discrete
// audio or standard mono.
func FileChannelLayout(layout audio.Layout) (audio.Layout, uint32, error) {
	if len(layout) < 1 || len(layout) > 8 {
		return nil, 0, fmt.Errorf("%w: FLAC encoder requires 1 to 8 channels", audio.ErrFormat)
	}
	if len(layout) == 1 && layout[0] == audio.Mono {
		return audio.Layout{audio.Mono}, 0, nil
	}
	var mask uint32
	var discrete audio.Layout
	for i, label := range layout {
		if label == "" || !utf8.ValidString(string(label)) || slices.Contains(layout[:i], label) {
			return nil, 0, fmt.Errorf("%w: invalid FLAC channel label %q", audio.ErrFormat, label)
		}
		if speaker, ok := audio.MaskFromLayout(audio.Layout{label}); ok {
			mask |= speaker
			continue
		}
		switch label {
		case audio.Mono, audio.WideFrontLeft, audio.WideFrontRight, audio.TopSideLeft,
			audio.TopSideRight, audio.BottomFrontLeft, audio.BottomFrontCenter,
			audio.BottomFrontRight, audio.SecondSubwoofer:
			return nil, 0, fmt.Errorf("%w: FLAC cannot assign speaker %q in a channel mask", audio.ErrFormat, label)
		}
		discrete = append(discrete, label)
	}
	return append(audio.LayoutFromMask(bits.OnesCount32(mask), mask), discrete...), mask, nil
}

// LayoutFromChannelMask returns the file layout for a mask with at most
// channels assigned speakers. Discrete channels have one-based plane labels.
func LayoutFromChannelMask(channels int, mask uint32) audio.Layout {
	layout := audio.LayoutFromMask(bits.OnesCount32(mask), mask)
	for len(layout) < channels {
		layout = append(layout, audio.Channel(fmt.Sprintf("channel-%d", len(layout)+1)))
	}
	return layout
}

// ParseChannelMask parses a hexadecimal FLAC channel mask comment.
func ParseChannelMask(value string) (uint32, bool) {
	if len(value) < 3 || !strings.EqualFold(value[:2], "0x") {
		return 0, false
	}
	mask, err := strconv.ParseUint(value[2:], 16, 32)
	return uint32(mask), err == nil
}

// ChannelLayoutFromTags reports the presented layout and, when needed, an
// index from each presented plane to its plane in the FLAC frames.
func ChannelLayoutFromTags(channels int, tags tagdata.Result) (audio.Layout, []int) {
	for _, field := range tags.Texts {
		if !strings.EqualFold(field.Name, ChannelMaskTag) {
			continue
		}
		for _, value := range field.Values {
			mask, ok := ParseChannelMask(value)
			if !ok || bits.OnesCount32(mask) > channels {
				continue
			}
			if bits.OnesCount32(mask) < channels {
				if layout, order := originalChannelLayout(channels, mask, tags); layout != nil {
					return layout, order
				}
			}
			return LayoutFromChannelMask(channels, mask), nil
		}
	}
	return audio.LayoutFromMask(channels, 0), nil
}

func originalChannelLayout(channels int, mask uint32, tags tagdata.Result) (audio.Layout, []int) {
	for _, field := range tags.Texts {
		if !strings.EqualFold(field.Name, ChannelLayoutTag) {
			continue
		}
		for _, value := range field.Values {
			var layout audio.Layout
			if !utf8.ValidString(value) || json.Unmarshal([]byte(value), &layout) != nil || len(layout) != channels {
				continue
			}
			fileLayout, layoutMask, err := FileChannelLayout(layout)
			if err != nil || layoutMask != mask || len(layout) == 1 && layout[0] == audio.Mono {
				continue
			}
			if slices.Equal(layout, fileLayout) {
				return layout, nil
			}
			order := make([]int, channels)
			for i, label := range layout {
				order[i] = slices.Index(fileLayout, label)
			}
			return layout, order
		}
	}
	return nil, nil
}
