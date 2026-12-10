package aac

import (
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// lcProfile is the ADTS profile field of AAC-LC, the object type minus one.
const lcProfile = 1

// layouts are the channel configurations of an ADTS header in the plane
// order the AAC decoder produces.
var layouts = [...]audio.Layout{
	1: {audio.Mono},
	2: {audio.FrontLeft, audio.FrontRight},
	3: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter},
	4: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackCenter},
	5: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackLeft, audio.BackRight},
	6: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight},
}

// supported checks the frames this package handles: AAC-LC, one raw data
// block and one to six channels.
func supported(h mpeg4audio.ADTSHeader) error {
	if h.Profile != lcProfile || h.NumRawDataBlocks != 0 ||
		h.ChannelConfiguration < 1 || int(h.ChannelConfiguration) >= len(layouts) ||
		h.FrameLength <= h.PayloadOffset() {
		return errorf("%w", media.ErrUnsupported)
	}
	return nil
}

// mapping connects ADTS to the aac codec. The native stream's header is the
// first frame header, 7 bytes or more.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecAAC }

// Identify builds the stream from the first frame header.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 {
		return media.Stream{}, media.NoMatch
	}
	h, err := mpeg4audio.ParseADTS(n.Headers[0])
	if err != nil || supported(h) != nil {
		return media.Stream{}, media.NoMatch
	}
	rate := mpeg4audio.SamplingFrequency(int(h.SamplingFrequencyIndex))
	return media.Stream{
		Codec:    CodecAAC,
		NativeID: n.ID,
		Config:   mpeg4audio.LCConfig(h.SamplingFrequencyIndex, h.ChannelConfiguration),
		Format: audio.Format{
			RateHz:   rate,
			Layout:   slices.Clone(layouts[h.ChannelConfiguration]),
			Encoding: encodingOf(int(h.ChannelConfiguration)),
		},
		TimeBase: rate,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe builds a header, with no payload, for the stream's configuration.
// ADTS stores the planes in the order of the layout.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecAAC {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	h, err := headerFor(s)
	if err != nil {
		return media.NativeStream{}, nil, err
	}
	h.FrameLength = mpeg4audio.ADTSHeaderSize
	head, err := mpeg4audio.BuildADTS(h)
	if err != nil {
		return media.NativeStream{}, nil, errorf("%w", err)
	}
	return media.NativeStream{ID: nativeID, Headers: [][]byte{head}, Format: s.Format.Clone()}, nil, nil
}

const nativeID = "aac-lc"

// headerFor derives the frame header fields from the stream's configuration.
// A stream with SBR or a program configuration cannot be written.
func headerFor(s media.Stream) (mpeg4audio.ADTSHeader, error) {
	asc, err := mpeg4audio.ParseASC(s.Config)
	if err != nil {
		return mpeg4audio.ADTSHeader{}, errorf("%w: %w", media.ErrUnsupported, err)
	}
	switch {
	case asc.ObjectType != 2 || asc.SBR == 1 || asc.PS == 1:
		return mpeg4audio.ADTSHeader{}, errorf("%w: only AAC-LC fits ADTS here", media.ErrUnsupported)
	case asc.FrameLengthFlag:
		return mpeg4audio.ADTSHeader{}, errorf("%w: 960-sample frames", media.ErrUnsupported)
	case asc.ChannelConfiguration < 1 || asc.ChannelConfiguration >= len(layouts):
		return mpeg4audio.ADTSHeader{}, errorf("%w: channel configuration %d", media.ErrUnsupported, asc.ChannelConfiguration)
	case asc.SamplingFrequencyIndex > 12:
		return mpeg4audio.ADTSHeader{}, errorf("%w: sampling frequency %d Hz has no ADTS index", media.ErrUnsupported, asc.SamplingFrequency)
	}
	return mpeg4audio.ADTSHeader{
		Profile:                lcProfile,
		SamplingFrequencyIndex: uint8(asc.SamplingFrequencyIndex),
		ChannelConfiguration:   uint8(asc.ChannelConfiguration),
		BufferFullness:         mpeg4audio.ADTSVariableBitRateBufferFullness,
	}, nil
}

// encodingOf is the decoder's output encoding for a channel count.
func encodingOf(channels int) audio.Encoding {
	if channels <= 2 {
		return audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	}
	return audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
}
