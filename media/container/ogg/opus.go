package ogg

import (
	"bytes"
	"context"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/xiph"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	tagvorbis "github.com/BeatGlow/audio/tag/vorbis"
)

// The Ogg Opus mapping of RFC 7845. The identification header is OpusHead
// and the comment header is OpusTags, which are the first two packets.
const (
	opusHeadMagic = "OpusHead"
	opusTagsMagic = "OpusTags"
	opusRate      = 48000
)

type opusMapping struct{}

var _ streamMapping = opusMapping{}

func (opusMapping) Container() string    { return Name }
func (opusMapping) Codec() media.CodecID { return CodecOpus }

// Identify implements media.Mapping. The first packet is OpusHead and the
// second is OpusTags, and both are needed.
func (opusMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 || n.ID != "" && n.ID != NativeOpus {
		return media.Stream{}, media.NoMatch
	}
	head, err := xiph.ParseHead(n.Headers[0])
	if err != nil {
		return media.Stream{}, media.NoMatch
	}
	if len(n.Headers) == 1 {
		return media.Stream{}, media.NeedMore
	}
	tags := n.Headers[1]
	if len(n.Headers) != 2 || len(tags) < len(opusTagsMagic) || string(tags[:len(opusTagsMagic)]) != opusTagsMagic {
		return media.Stream{}, media.NoMatch
	}
	// A malformed comment keeps the fields read before the damage.
	meta, _ := tagvorbis.ParseOpus(tags)
	return media.Stream{
		Codec:    CodecOpus,
		NativeID: NativeOpus,
		Config:   bytes.Clone(n.Headers[0]),
		Format: audio.Format{
			RateHz:   opusRate,
			Layout:   head.Layout(),
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		},
		TimeBase: opusRate,
		PreSkip:  head.PreSkip,
		Frames:   media.NoTime,
		Metadata: meta,
	}, media.Matched
}

// Describe implements media.Mapping. The stored channels keep the order of
// the layout, because the codec reorders them to the Opus channel mapping.
func (m opusMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	return describe(m, NativeOpus, s)
}

func (opusMapping) headers(ctx context.Context, s media.Stream, md tag.Metadata, strict bool) ([][]byte, error) {
	if _, err := xiph.ParseHead(s.Config); err != nil {
		return nil, fmt.Errorf("ogg: %w: not an OpusHead packet", errBadStream)
	}
	tags, err := tagvorbis.EncodeOpus(ctx, md, tagvorbis.Options{Strict: strict})
	if err != nil {
		return nil, err
	}
	return [][]byte{bytes.Clone(s.Config), tags}, nil
}

func (opusMapping) muxRules() muxRules { return muxRules{} }

func (opusMapping) newTimer(media.Stream) timer { return opusTimer{} }

// opusTimer reads packet lengths from the table of contents in ticks of
// 48 kHz.
type opusTimer struct{}

func (opusTimer) restart()                    {}
func (opusTimer) carries() bool               { return false }
func (opusTimer) next(p []byte) (int64, bool) { return xiph.PacketTicks(p) }
