package ape

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/media"
)

// nativeID is the native ID of a stream of the given Monkey's Audio version.
func nativeID(version int) string { return fmt.Sprintf("MAC %d", version) }

// parseConfig parses the file's descriptor and header bytes, which are the
// stream's Config.
func parseConfig(config []byte) (ape.Header, bool) {
	h, err := ape.Read(bytes.NewReader(config), math.MaxInt64)
	if err != nil || int64(len(config)) != h.ConfigSize() {
		return ape.Header{}, false
	}
	return h, true
}

type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecAPE }

// Identify builds the stream from the descriptor and header bytes, the
// native stream's one header. The native format supplies the channel layout;
// the rate and the encoding come from the header.
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) != 1 {
		return media.Stream{}, media.NoMatch
	}
	h, ok := parseConfig(n.Headers[0])
	if !ok || n.ID != nativeID(h.Version) {
		return media.Stream{}, media.NoMatch
	}
	kind := audio.SignedPCM
	if h.FloatingPoint() {
		kind = audio.FloatPCM
	}
	format := audio.Format{
		RateHz:   h.Rate,
		Layout:   slices.Clone(n.Format.Layout),
		Encoding: audio.Encoding{Kind: kind, Bits: h.Depth},
	}
	if len(format.Layout) != h.Channels {
		format.Layout = audio.LayoutFromMask(h.Channels, 0)
	}
	return media.Stream{
		Codec:    CodecAPE,
		NativeID: n.ID,
		Config:   slices.Clone(n.Headers[0]),
		Format:   format,
		TimeBase: h.Rate,
		Frames:   (h.Frames-1)*h.FrameBlocks + h.FinalBlocks,
	}, media.Matched
}

// Describe gives the native form of a stream. The planes are stored in the
// layout's order.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecAPE {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	h, ok := parseConfig(s.Config)
	if !ok {
		return media.NativeStream{}, nil, errorf("invalid configuration: %w", io.ErrUnexpectedEOF)
	}
	return media.NativeStream{
		ID:      nativeID(h.Version),
		Headers: [][]byte{slices.Clone(s.Config)},
		Format:  s.Format.Clone(),
	}, nil, nil
}
