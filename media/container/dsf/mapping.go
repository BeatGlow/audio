package dsf

import (
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/media"
)

// channelType returns the DSF channel type of a layout, or zero.
func channelType(l audio.Layout) uint32 {
	for kind := uint32(1); kind <= 7; kind++ {
		if slices.Equal(dsd.DSFLayout(kind), l) {
			return kind
		}
	}
	return 0
}

type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecDSD }

// Identify builds the stream from the native format: the one-bit rate and
// the channel layout. The demuxer adds the length.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativeID || n.Format.RateHz <= 0 || channelType(n.Format.Layout) == 0 {
		return media.Stream{}, media.NoMatch
	}
	layout := slices.Clone(n.Format.Layout)
	return media.Stream{
		Codec:    CodecDSD,
		NativeID: n.ID,
		Format:   audio.Format{Layout: layout},
		DSD:      &media.DSDFormat{RateHz: n.Format.RateHz, Layout: slices.Clone(layout)},
		TimeBase: n.Format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream. It fails for a layout DSF has
// no channel type for.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecDSD || s.DSD == nil {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	if channelType(s.DSD.Layout) == 0 {
		return media.NativeStream{}, nil, errorf("%w: channel layout %v", audio.ErrFormat, s.DSD.Layout)
	}
	return media.NativeStream{
		ID:     nativeID,
		Format: audio.Format{RateHz: s.DSD.RateHz, Layout: slices.Clone(s.DSD.Layout)},
	}, nil, nil
}
