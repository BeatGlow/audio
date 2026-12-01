package bitstream

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/header"
)

type dsdHeader struct {
	header.Info
	layout audio.Layout
}

func readDSDHeader(file io.ReaderAt, size int64, container string) (dsdHeader, error) {
	info, err := header.Read(file, size, container)
	if errors.Is(err, header.ErrUnsupported) {
		return dsdHeader{}, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	if err != nil {
		return dsdHeader{}, err
	}
	if info.DSFChannelType != 0 {
		return dsdHeader{Info: info, layout: dsfLayout(info.DSFChannelType)}, nil
	}
	return dsdHeader{Info: info, layout: dffLayout(info.DFFChannelIDs)}, nil
}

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
