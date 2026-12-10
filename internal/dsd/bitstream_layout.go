package dsd

import (
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
)

func dffLayout(ids []string) audio.Layout {
	if len(ids) == 1 {
		return audio.MonoLayout
	}
	layout := make(audio.Layout, 0, len(ids))
	for ch, id := range ids {
		position := dffSpeaker(id)
		if position == "" || slices.Contains(layout, position) {
			position = audio.Channel(fmt.Sprintf("channel-%d", ch+1))
		}
		layout = append(layout, position)
	}
	return layout
}

func dsfLayout(kind uint32) audio.Layout {
	switch kind {
	case 1:
		return audio.MonoLayout
	case 2:
		return audio.StereoLayout
	case 3:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}
	case 4:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight}
	case 5:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer}
	case 6:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackLeft, audio.BackRight}
	case 7:
		return audio.Surround51Layout
	default:
		return nil
	}
}

func dffSpeaker(id string) audio.Channel {
	switch id {
	case "SLFT", "MLFT":
		return audio.FrontLeft
	case "SRGT", "MRGT":
		return audio.FrontRight
	case "C   ":
		return audio.FrontCenter
	case "LFE ":
		return audio.Subwoofer
	case "LS  ":
		return audio.BackLeft
	case "RS  ":
		return audio.BackRight
	default:
		return ""
	}
}
