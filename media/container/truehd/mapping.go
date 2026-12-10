package truehd

import (
	"github.com/BeatGlow/audio"
	internal "github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
)

// nativeID is the native stream ID.
const nativeID = "truehd"

// accessUnitFormat is the format the decoder reports for a stream that
// starts with the access unit. The decoder derives the layout from the major
// sync and the restart headers of the substreams.
func accessUnitFormat(unit []byte) (audio.Format, error) {
	var d internal.Decoder
	if _, err := d.Decode(unit); err != nil {
		return audio.Format{}, err
	}
	return d.PCMFormat(), nil
}

// mapping connects the standalone stream to the codec. The native stream's
// one header is the first access unit, whole.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecTrueHD }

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
		Codec:    CodecTrueHD,
		NativeID: n.ID,
		Format:   format,
		TimeBase: format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream. There is no muxer, so the
// native stream has no header, and the planes are in the layout's order.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecTrueHD {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{ID: nativeID, Format: s.Format.Clone()}, nil, nil
}
