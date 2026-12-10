package xiph

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Errors of OpusHead validation.
var (
	// ErrMalformed reports Opus data that breaks RFC 6716 or RFC 7845.
	ErrMalformed = media.Corruptf("malformed Opus data")
	// ErrUnsupported reports an Opus feature this module does not decode.
	ErrUnsupported = errors.New("unsupported Opus format")
)

// SilentChannel is the channel mapping entry of a silent output channel.
const SilentChannel = 255

// VorbisLayout returns the speaker order of the Vorbis I specification, also
// used by Opus mapping family 1, for one through eight channels, and
// discrete labels beyond.
func VorbisLayout(channels int) audio.Layout {
	switch channels {
	case 3:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight}
	case 5:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight}
	case 6:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	case 7:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.SideLeft, audio.SideRight, audio.BackCenter, audio.Subwoofer}
	case 8:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	default:
		return audio.LayoutFromMask(channels, 0)
	}
}

// PacketTicks returns the length of an Opus packet in ticks of 48 kHz from its
// table of contents, RFC 6716 section 3.1. It reports false for an empty
// packet or a code 3 packet that lacks its frame count byte.
func PacketTicks(p []byte) (int64, bool) {
	if len(p) == 0 {
		return 0, false
	}
	toc := p[0]
	var size int64
	switch c := toc >> 3; {
	case c < 12:
		// SILK and hybrid: 10, 20, 40 and 60 ms.
		size = [4]int64{480, 960, 1920, 2880}[c&3]
	case c < 16:
		// Hybrid, 10 and 20 ms.
		size = [2]int64{480, 960}[c&1]
	default:
		// CELT: 2.5, 5, 10 and 20 ms.
		size = [4]int64{120, 240, 480, 960}[c&3]
	}
	switch toc & 3 {
	case 0:
		return size, true
	case 1, 2:
		return 2 * size, true
	}
	if len(p) < 2 {
		return 0, false
	}
	return int64(p[1]&0x3f) * size, true
}

// Head is a validated OpusHead identification header, RFC 7845 section 5.1.
type Head struct {
	Channels int
	// Family is the channel mapping family: 0 for mono and stereo, 1 for up to
	// eight channels in Vorbis order, 255 for channels without positions.
	Family    int
	PreSkip   int64
	InputRate int
	// Gain is the output gain in Q7.8 dB.
	Gain int16
	// Streams and Coupled count the coded streams and the coupled ones. Mapping
	// borrows from the header, and holds one entry per output channel.
	Streams, Coupled int
	Mapping          []byte
}

// ParseHead validates an OpusHead packet with the channel mapping rules of the
// decoder. The error wraps ErrMalformed or, for a version or mapping family
// this module does not read, ErrUnsupported.
func ParseHead(head []byte) (Head, error) {
	if len(head) < 19 || string(head[:8]) != "OpusHead" {
		return Head{}, fmt.Errorf("%w: missing identification header", ErrMalformed)
	}
	if head[8]&0xf0 != 0 {
		return Head{}, fmt.Errorf("%w: identification header version %d", ErrUnsupported, head[8])
	}
	channels, family := int(head[9]), head[18]
	if channels == 0 || family == 0 && channels > 2 || family == 1 && channels > 8 {
		return Head{}, fmt.Errorf("%w: channel count %d for mapping family %d", ErrMalformed, channels, family)
	}
	h := Head{
		Channels:  channels,
		Family:    int(family),
		PreSkip:   int64(binary.LittleEndian.Uint16(head[10:])),
		InputRate: int(binary.LittleEndian.Uint32(head[12:])),
		Gain:      int16(binary.LittleEndian.Uint16(head[16:])),
	}
	if family == 0 {
		h.Mapping, h.Streams, h.Coupled = []byte{0, 1}[:channels], 1, channels-1
		return h, nil
	}
	if family != 1 && family != 255 {
		return Head{}, fmt.Errorf("%w: channel mapping family %d", ErrUnsupported, family)
	}
	if len(head) < 21+channels {
		return Head{}, fmt.Errorf("%w: truncated channel mapping", ErrMalformed)
	}
	h.Streams, h.Coupled = int(head[19]), int(head[20])
	coded := h.Streams + h.Coupled
	if h.Streams == 0 || h.Coupled > h.Streams || coded > 255 {
		return Head{}, fmt.Errorf("%w: invalid channel mapping stream counts", ErrMalformed)
	}
	h.Mapping = head[21 : 21+channels]
	for _, c := range h.Mapping {
		if c != SilentChannel && int(c) >= coded {
			return Head{}, fmt.Errorf("%w: channel mapping index %d", ErrMalformed, c)
		}
	}
	return h, nil
}

// Layout returns the speaker order of the stream. RFC 7845 assigns no speaker
// positions to family 255 beyond stereo, so those channels get discrete
// labels.
func (h Head) Layout() audio.Layout {
	if h.Family == 255 && h.Channels > 2 {
		layout := make(audio.Layout, h.Channels)
		for i := range layout {
			layout[i] = audio.Channel(fmt.Sprintf("channel-%d", i+1))
		}
		return layout
	}
	return VorbisLayout(h.Channels)
}
