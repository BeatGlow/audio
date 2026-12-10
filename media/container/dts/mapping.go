package dts

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/media"
)

// nativeID is the native stream ID.
const nativeID = "dts"

// accessUnitFormat is the format the decoder reports for a stream that
// starts with the access unit.
func accessUnitFormat(unit []byte) (audio.Format, error) {
	d, err := dts.NewDecoder(unit)
	if err != nil {
		return audio.Format{}, err
	}
	return d.PCMFormat(), nil
}

// mapping connects the stream to the codec. The native stream's one header
// is the first access unit, whole. The codec takes no configuration.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecDTS }

// Identify builds the stream from the first access unit.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativeID || len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	format, err := accessUnitFormat(n.Headers[0])
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecDTS,
		NativeID: n.ID,
		Format:   format,
		TimeBase: format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream. There is no muxer, so the
// native stream has no header, and the planes are in the layout's order.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecDTS {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{ID: nativeID, Format: s.Format.Clone()}, nil, nil
}
