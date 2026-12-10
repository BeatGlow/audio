package ac3

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
)

// Native stream IDs.
const (
	nativeAC3  = "ac3"
	nativeEAC3 = "eac3"
)

// packetFormat is the format the decoder reports for a stream that starts
// with packet. The decoder derives the layout from the first syncframe, and
// from the dependent syncframe that follows it in E-AC-3.
func packetFormat(packet []byte, enhanced bool) (audio.Format, error) {
	d, err := dolby.NewDecoder(packet, enhanced)
	if err != nil {
		return audio.Format{}, err
	}
	return d.PCMFormat(), nil
}

// mapping connects the standalone stream to one codec. The native stream's
// one header is the first packet, whole.
type mapping struct{ codec media.CodecID }

func (m mapping) Container() string    { return Name }
func (m mapping) Codec() media.CodecID { return m.codec }

func (m mapping) native() string {
	if m.codec == CodecEAC3 {
		return nativeEAC3
	}
	return nativeAC3
}

// Identify builds the stream from the first packet.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != m.native() || len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	format, err := packetFormat(n.Headers[0], m.codec == CodecEAC3)
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    m.codec,
		NativeID: n.ID,
		Format:   format,
		TimeBase: format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream. There is no muxer, so the
// native stream has no header, and the planes are in the layout's order.
func (m mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != m.codec {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{ID: m.native(), Format: s.Format.Clone()}, nil, nil
}
