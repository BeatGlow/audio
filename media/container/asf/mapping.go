package asf

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// WAVEFORMATEX format tags of the WMA variants.
const (
	tagVoice    = 0x000a
	tagV1       = 0x0160
	tagV2       = 0x0161
	tagPro      = 0x0162
	tagLossless = 0x0163
)

// nativeID is the native ID of a stream with the given format tag.
func nativeID(tag uint16) string { return fmt.Sprintf("0x%04x", tag) }

type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecWMA }

// Identify builds the stream from the WAVEFORMATEX, the native stream's one
// header. The rate and the channel count come from it, and the encoding is a
// guess for the decoder to correct: 32-bit floating point, or the bit depth
// of a Lossless stream.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) != 1 {
		return media.Stream{}, media.NoMatch
	}
	config := n.Headers[0]
	if len(config) < 18 {
		return media.Stream{}, media.NoMatch
	}
	tag := binary.LittleEndian.Uint16(config)
	switch tag {
	case tagVoice, tagV1, tagV2, tagPro, tagLossless:
	default:
		return media.Stream{}, media.NoMatch
	}
	if n.ID != nativeID(tag) {
		return media.Stream{}, media.NoMatch
	}
	channels := int(binary.LittleEndian.Uint16(config[2:]))
	rate := int(binary.LittleEndian.Uint32(config[4:]))
	enc := audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	if tag == tagLossless {
		bits := int(binary.LittleEndian.Uint16(config[14:]))
		if len(config) >= 20 {
			bits = int(binary.LittleEndian.Uint16(config[18:]))
		}
		enc = audio.Encoding{Kind: audio.SignedPCM, Bits: bits}
	}
	format := audio.Format{RateHz: rate, Layout: slices.Clone(n.Format.Layout), Encoding: enc}
	if len(format.Layout) != channels && channels > 0 && channels <= 8 {
		format.Layout = audio.LayoutFromMask(channels, 0)
	}
	return media.Stream{
		Codec:    CodecWMA,
		NativeID: n.ID,
		Config:   slices.Clone(config),
		Format:   format,
		TimeBase: rate,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream. The planes are stored in the
// layout's order.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecWMA {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	if len(s.Config) < 18 {
		return media.NativeStream{}, nil, errorf("invalid configuration: %w", media.ErrUnsupported)
	}
	return media.NativeStream{
		ID:      nativeID(binary.LittleEndian.Uint16(s.Config)),
		Headers: [][]byte{slices.Clone(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}
