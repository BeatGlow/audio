package ogg

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/flacmeta"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// The Ogg FLAC mapping of RFC 9639 section 10.1. The first packet holds the
// mapping signature, the number of header packets that follow it, and the
// native FLAC signature and STREAMINFO block. Each later header packet is one
// metadata block, and the block with the last-block flag ends them.
const (
	flacPrefix        = "\x7fFLAC\x01\x00"
	flacIDSize        = len(flacPrefix) + 2 + len(core.Signature) + 4 + core.StreamInfoSize
	flacBlockHeader   = 4
	flacInfoOffset    = len(flacPrefix) + 2 + len(core.Signature) + flacBlockHeader
	flacMinBlockLimit = 16
)

type flacMapping struct{}

var _ streamMapping = flacMapping{}

func (flacMapping) Container() string    { return Name }
func (flacMapping) Codec() media.CodecID { return CodecFLAC }

// flacHead parses the identification packet.
func flacHead(packet []byte) (info core.StreamHeader, count int, ok bool) {
	if len(packet) != flacIDSize || string(packet[:len(flacPrefix)]) != flacPrefix {
		return core.StreamHeader{}, 0, false
	}
	info, err := core.ParseStreamHeader(packet[len(flacPrefix)+2:])
	if err != nil || info.SampleRate == 0 || info.BitDepth < 4 ||
		info.MinBlockSize < flacMinBlockLimit || info.MaxBlockSize < flacMinBlockLimit {
		return core.StreamHeader{}, 0, false
	}
	return info, int(binary.BigEndian.Uint16(packet[len(flacPrefix):])), true
}

// Identify implements media.Mapping. It asks for header packets until the
// block that has the last-block flag, and checks the count the identification
// packet states, when it is not zero.
func (flacMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if len(n.Headers) == 0 || n.ID != "" && n.ID != NativeFLAC {
		return media.Stream{}, media.NoMatch
	}
	info, count, ok := flacHead(n.Headers[0])
	if !ok {
		return media.Stream{}, media.NoMatch
	}
	last := info.LastMetadata
	var tags tagdata.Result
	for i, block := range n.Headers[1:] {
		if last || i >= maxHeaders {
			return media.Stream{}, media.NoMatch
		}
		if len(block) < flacBlockHeader || int(binary.BigEndian.Uint32(block)&0xffffff) != len(block)-flacBlockHeader {
			return media.Stream{}, media.NoMatch
		}
		last = block[0]&0x80 != 0
		_ = core.ReadPacketTags(block, &tags)
	}
	if !last {
		return media.Stream{}, media.NeedMore
	}
	if count != 0 && count != len(n.Headers)-1 {
		return media.Stream{}, media.NoMatch
	}

	layout, _ := core.ChannelLayoutFromTags(info.Channels, tags)
	frames := media.NoTime
	if info.TotalSamples != 0 {
		frames = int64(info.TotalSamples)
	}
	return media.Stream{
		Codec:    CodecFLAC,
		NativeID: NativeFLAC,
		Config:   bytes.Clone(n.Headers[0][flacInfoOffset:]),
		Format: audio.Format{
			RateHz:   info.SampleRate,
			Layout:   layout,
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: info.BitDepth},
		},
		TimeBase: info.SampleRate,
		Frames:   frames,
		Metadata: tags.Metadata(),
	}, media.Matched
}

// Describe implements media.Mapping. The codec orders the channels of its
// packets, so the stored plane order is the layout order.
func (m flacMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	return describe(m, NativeFLAC, s)
}

func (flacMapping) headers(ctx context.Context, s media.Stream, md tag.Metadata, strict bool) ([][]byte, error) {
	if len(s.Config) != core.StreamInfoSize {
		return nil, fmt.Errorf("ogg: %w: STREAMINFO has %d bytes", errBadStream, len(s.Config))
	}
	blocks, err := flacmeta.Blocks(ctx, s.Format.Layout, md, strict, true)
	if err != nil {
		return nil, err
	}
	id := make([]byte, 0, flacIDSize)
	id = append(id, flacPrefix...)
	id = binary.BigEndian.AppendUint16(id, uint16(len(blocks)))
	id = append(id, core.Signature...)
	flag := byte(0) // STREAMINFO, not last: the blocks follow.
	if len(blocks) == 0 {
		flag = 0x80
	}
	id = append(id, flag, 0, 0, core.StreamInfoSize)
	id = append(id, s.Config...)
	return append([][]byte{id}, blocks...), nil
}

func (flacMapping) muxRules() muxRules {
	return muxRules{zeroHeaderGranule: true, emptyEnd: true}
}

func (flacMapping) newTimer(s media.Stream) timer {
	info, err := core.ParseStreamInfo(s.Config)
	if err != nil {
		return nil
	}
	return &flacTimer{info: info.StreamInfo, parser: core.NewHeaderParser()}
}

// flacTimer reads the length of a packet from its frame header. A packet is
// one frame.
type flacTimer struct {
	info   core.StreamInfo
	parser *core.HeaderParser
}

func (*flacTimer) restart()      {}
func (*flacTimer) carries() bool { return false }

func (t *flacTimer) next(p []byte) (int64, bool) {
	if len(p) == 0 {
		return 0, true
	}
	f, err := t.parser.Parse(p, t.info)
	if err != nil {
		return 0, false
	}
	return int64(f.BlockSize), true
}
