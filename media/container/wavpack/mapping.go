package wavpack

import (
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The native IDs of the streams.
const (
	nativeDSDID = "WavPack DSD"
	nativePCMID = "WavPack PCM"
)

type dsdMapping struct{}

func (dsdMapping) Container() string    { return Name }
func (dsdMapping) Codec() media.CodecID { return CodecDSD }

// Identify builds the stream from the native format: the one-bit rate and
// the channel layout. The demuxer adds the length.
func (dsdMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativeDSDID || n.Format.RateHz <= 0 || len(n.Format.Layout) == 0 {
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

// Describe gives the native form of a stream.
func (dsdMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecDSD || s.DSD == nil {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{
		ID:     nativeDSDID,
		Format: audio.Format{RateHz: s.DSD.RateHz, Layout: slices.Clone(s.DSD.Layout)},
	}, nil, nil
}

type pcmMapping struct{}

func (pcmMapping) Container() string    { return Name }
func (pcmMapping) Codec() media.CodecID { return CodecWavPack }

// Identify builds the stream from the native format. The demuxer adds the
// configuration and the length.
func (pcmMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativePCMID || n.Format.RateHz <= 0 || len(n.Format.Layout) == 0 {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecWavPack,
		NativeID: n.ID,
		Format:   n.Format.Clone(),
		TimeBase: n.Format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe gives the native form of a stream.
func (pcmMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecWavPack {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{ID: nativePCMID, Format: s.Format.Clone()}, nil, nil
}
