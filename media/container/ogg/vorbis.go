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

// The Ogg Vorbis mapping of the Vorbis I specification, section A.2. The
// identification, comment and setup headers are the first three packets.
const (
	vorbisCommentHead = "\x03vorbis"
	vorbisSetupHead   = "\x05vorbis"
)

type vorbisMapping struct{}

var _ streamMapping = vorbisMapping{}

func (vorbisMapping) Container() string    { return Name }
func (vorbisMapping) Codec() media.CodecID { return CodecVorbis }

// vorbisTimer measures a packet by its block size.
type vorbisTimer struct{ *xiph.VorbisTimer }

func (t vorbisTimer) restart()                    { t.Restart() }
func (t vorbisTimer) carries() bool               { return true }
func (t vorbisTimer) next(p []byte) (int64, bool) { return t.Next(p) }

// Identify implements media.Mapping. It needs the three header packets.
func (vorbisMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 || n.ID != "" && n.ID != NativeVorbis {
		return media.Stream{}, media.NoMatch
	}
	id, ok := xiph.ParseVorbisID(n.Headers[0])
	if !ok {
		return media.Stream{}, media.NoMatch
	}
	if len(n.Headers) > 1 {
		c := n.Headers[1]
		if len(c) < len(vorbisCommentHead)+1 || string(c[:len(vorbisCommentHead)]) != vorbisCommentHead || c[len(c)-1]&1 == 0 {
			return media.Stream{}, media.NoMatch
		}
	}
	if len(n.Headers) > 2 {
		s := n.Headers[2]
		if len(s) < len(vorbisSetupHead) || string(s[:len(vorbisSetupHead)]) != vorbisSetupHead {
			return media.Stream{}, media.NoMatch
		}
	}
	switch {
	case len(n.Headers) < 3:
		return media.Stream{}, media.NeedMore
	case len(n.Headers) > 3:
		return media.Stream{}, media.NoMatch
	}
	// A malformed comment keeps the fields read before the damage.
	meta, _ := tagvorbis.ParseVorbis(n.Headers[1])
	return media.Stream{
		Codec:    CodecVorbis,
		NativeID: NativeVorbis,
		Config:   xiph.Lace(n.Headers),
		Format: audio.Format{
			RateHz:   id.Rate,
			Layout:   xiph.VorbisLayout(id.Channels),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		},
		TimeBase: id.Rate,
		Frames:   media.NoTime,
		Metadata: meta,
	}, media.Matched
}

// Describe implements media.Mapping. The stored channels keep the layout
// order, which is the Vorbis order.
func (m vorbisMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	return describe(m, NativeVorbis, s)
}

func (vorbisMapping) headers(ctx context.Context, s media.Stream, md tag.Metadata, strict bool) ([][]byte, error) {
	headers, err := xiph.Unlace(s.Config, 3)
	if err != nil {
		return nil, fmt.Errorf("ogg: %w: Vorbis headers are not in Xiph lacing", errBadStream)
	}
	if _, ok := xiph.ParseVorbisID(headers[0]); !ok || !bytes.HasPrefix(headers[2], []byte(vorbisSetupHead)) {
		return nil, fmt.Errorf("ogg: %w: not Vorbis headers", errBadStream)
	}
	comments, err := tagvorbis.EncodeVorbis(ctx, md, tagvorbis.Options{Strict: strict})
	if err != nil {
		return nil, err
	}
	return [][]byte{bytes.Clone(headers[0]), comments, bytes.Clone(headers[2])}, nil
}

func (vorbisMapping) muxRules() muxRules {
	return muxRules{zeroHeaderGranule: true, lastOnOwnPage: true}
}

func (vorbisMapping) newTimer(s media.Stream) timer {
	t, err := xiph.NewVorbisTimer(s.Config)
	if err != nil {
		return nil
	}
	return vorbisTimer{t}
}
