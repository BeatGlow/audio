// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

package truehd

import (
	"fmt"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Two declarations can share the highest substream. Choose the assignment
// whose speakers match the decoded channel count. For example, FFmpeg can
// declare 3.0 as well as 4.0 for a presentation with a coded back center.
func nativePresentation(unit AccessUnit) (uint8, pcmformat.ChannelLayout, error) {
	masks := unit.Format.PresentationMasks
	// Only the fourth presentation can use substream 3 and object coding.
	top := bits.Len8(masks[0]|masks[1]|masks[2]) - 1
	channels := int(unit.Substreams[top].Restart.MaxMatrixChannel) + 1
	var mask uint8
	var layout pcmformat.ChannelLayout
	for i, candidate := range masks[:objectSubstream] {
		if bits.Len8(candidate)-1 != top {
			continue
		}
		speakers := presentationLayout(unit.Format, i, channels)
		if len(speakers) != channels {
			continue
		}
		if layout != nil && (mask != candidate || !slices.Equal(layout, speakers)) {
			return 0, nil, fmt.Errorf("%w: ambiguous %d-channel presentation", ErrUnsupported, channels)
		}
		mask, layout = candidate, speakers
	}
	if layout == nil {
		return 0, nil, fmt.Errorf("%w: %d-channel presentation ending at substream %d", ErrUnsupported, channels, top)
	}
	return mask, layout, nil
}

func presentationLayout(format Format, presentation, channels int) pcmformat.ChannelLayout {
	switch presentation {
	case 0:
		switch channels {
		case 1:
			return pcmformat.ChannelLayout{pcmformat.Mono}
		case 2:
			return pcmformat.ChannelLayout{pcmformat.FrontLeft, pcmformat.FrontRight}
		}
	case 1:
		return assignmentLayout(uint16(format.SixChannelAssignment))
	case 2:
		return assignmentLayout(format.EightChannelAssignment)
	}
	return nil
}

func assignmentLayout(assignment uint16) pcmformat.ChannelLayout {
	// Accept the channel combinations verified against independent PCM.
	switch assignment {
	case 0x03, 0x05, 0x07, 0x0b, 0x0f, 0x4f, 0x83, 0x87:
	default:
		return nil
	}
	layout := pcmformat.ChannelLayout{pcmformat.FrontLeft, pcmformat.FrontRight}
	if assignment&0x02 != 0 {
		layout = append(layout, pcmformat.FrontCenter)
	}
	if assignment&0x04 != 0 {
		layout = append(layout, pcmformat.LFE)
	}
	if assignment&0x08 != 0 {
		layout = append(layout, pcmformat.SideLeft, pcmformat.SideRight)
	}
	if assignment&0x40 != 0 {
		layout = append(layout, pcmformat.BackLeft, pcmformat.BackRight)
	}
	if assignment&0x80 != 0 {
		layout = append(layout, pcmformat.BackCenter)
	}
	return layout
}
