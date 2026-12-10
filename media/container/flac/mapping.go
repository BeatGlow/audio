package flac

import (
	"bytes"
	"fmt"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
)

// mapping connects the container to the flac codec. The native stream has
// the STREAMINFO body as its only header.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecFLAC }

// Identify turns STREAMINFO and a channel layout into a stream. The format
// supplies the layout. An empty layout takes the default for the channel
// count.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != NativeID || len(n.Headers) != 1 {
		return media.Stream{}, media.NoMatch
	}
	info, err := core.ParseStreamInfo(n.Headers[0])
	if err != nil || info.SampleRate == 0 || info.BitDepth < 4 {
		return media.Stream{}, media.NoMatch
	}
	f := n.Format.Clone()
	if len(f.Layout) == 0 {
		f.Layout = audio.LayoutFromMask(info.Channels, 0)
	}
	if len(f.Layout) != info.Channels {
		return media.Stream{}, media.NoMatch
	}
	f.RateHz = info.SampleRate
	f.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: info.BitDepth}
	frames := media.NoTime
	if info.TotalSamples != 0 {
		frames = int64(info.TotalSamples)
	}
	return media.Stream{
		Codec:    CodecFLAC,
		NativeID: NativeID,
		Config:   bytes.Clone(n.Headers[0]),
		Format:   f,
		TimeBase: info.SampleRate,
		Frames:   frames,
	}, media.Matched
}

// Describe gives STREAMINFO as the stream's header. The codec orders the
// channels of its packets, so the stored plane order is the layout order.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if err := checkStream(s); err != nil {
		return media.NativeStream{}, nil, err
	}
	return media.NativeStream{
		ID:      NativeID,
		Headers: [][]byte{bytes.Clone(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}

// checkStream checks that a stream is a FLAC stream the container can write.
func checkStream(s media.Stream) error {
	if s.Codec != CodecFLAC {
		return fmt.Errorf("flac: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	info, err := core.ParseStreamInfo(s.Config)
	if err != nil {
		return fmt.Errorf("flac: %w", err)
	}
	f := s.Format
	switch {
	case f.Encoding.Kind != audio.SignedPCM || f.Encoding.Bits != info.BitDepth ||
		info.BitDepth < 8 || info.BitDepth > 32:
		return fmt.Errorf("flac: %w: STREAMINFO has %d-bit samples, the format has %v %d-bit",
			audio.ErrFormat, info.BitDepth, f.Encoding.Kind, f.Encoding.Bits)
	case len(f.Layout) != info.Channels || f.RateHz != info.SampleRate:
		return fmt.Errorf("flac: %w: STREAMINFO has %d channels at %d Hz, the format has %d at %d Hz",
			audio.ErrFormat, info.Channels, info.SampleRate, len(f.Layout), f.RateHz)
	}
	return nil
}
