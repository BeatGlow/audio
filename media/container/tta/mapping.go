package tta

import (
	"bytes"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// mapping connects the container to the tta codec. The native stream has
// the 22-byte file header as its only header.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecTTA }

// Identify turns the header into a stream. The channel layout is the WAVE
// order for the channel count, because TTA1 stores no channel mask.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != NativeID || len(n.Headers) != 1 || len(n.Headers[0]) != headerSize {
		return media.Stream{}, media.NoMatch
	}
	h, err := parseHeader(n.Headers[0])
	if err != nil || h.channels > 8 || h.bits != 8 && h.bits != 16 && h.bits != 24 {
		return media.Stream{}, media.NoMatch
	}
	frames := media.NoTime
	if h.samples != 0 {
		frames = int64(h.samples)
	}
	return media.Stream{
		Codec:    CodecTTA,
		NativeID: NativeID,
		Config:   bytes.Clone(n.Headers[0]),
		Format: audio.Format{
			RateHz:   h.rate,
			Layout:   audio.LayoutFromMask(h.channels, 0),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: h.bits},
		},
		TimeBase: h.rate,
		Frames:   frames,
	}, media.Matched
}

// Describe gives the header as the stream's native header. The codec
// stores the channels in the WAVE order, so the planes keep the layout's.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecTTA {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	if _, err := parseHeader(s.Config); err != nil || len(s.Config) != headerSize {
		return media.NativeStream{}, nil, errorf("%w: invalid configuration", audio.ErrFormat)
	}
	return media.NativeStream{
		ID:      NativeID,
		Headers: [][]byte{bytes.Clone(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}
