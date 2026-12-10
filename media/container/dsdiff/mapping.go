package dsdiff

import (
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

type mapping struct {
	codec media.CodecID
	id    string // The compression type.
}

func (mapping) Container() string      { return Name }
func (m mapping) Codec() media.CodecID { return m.codec }

// Identify builds the stream from the native format: the one-bit rate and
// the channel layout. The demuxer adds the length.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != m.id || n.Format.RateHz <= 0 || len(n.Format.Layout) == 0 {
		return media.Stream{}, media.NoMatch
	}
	layout := slices.Clone(n.Format.Layout)
	return media.Stream{
		Codec:    m.codec,
		NativeID: n.ID,
		Format:   audio.Format{Layout: layout},
		DSD:      &media.DSDFormat{RateHz: n.Format.RateHz, Layout: slices.Clone(layout)},
		TimeBase: n.Format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream.
func (m mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != m.codec || s.DSD == nil {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{
		ID:     m.id,
		Format: audio.Format{RateHz: s.DSD.RateHz, Layout: slices.Clone(s.DSD.Layout)},
	}, nil, nil
}
