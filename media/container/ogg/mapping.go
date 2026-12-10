package ogg

import (
	"context"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// streamMapping is a media.Mapping with what the demuxer and muxer need to
// read and write the stream of one codec.
type streamMapping interface {
	media.Mapping

	// newTimer measures the packets of a stream, or returns nil when the
	// packets give no length.
	newTimer(s media.Stream) timer

	// headers builds the header packets of a stream with the given
	// metadata, in the order they are written.
	headers(ctx context.Context, s media.Stream, md tag.Metadata, strict bool) ([][]byte, error)

	// muxRules tells the muxer how the mapping lays out its pages.
	muxRules() muxRules
}

// muxRules are the mapping-specific page rules of the muxer.
type muxRules struct {
	// zeroHeaderGranule writes header pages with the granule zero, even a
	// page on which no header packet ends.
	zeroHeaderGranule bool

	// lastOnOwnPage puts the last packet of the stream on its own page, so a
	// reader can apply its end trim against the granule before it.
	lastOnOwnPage bool

	// emptyEnd writes an empty packet when the stream has no audio packet.
	emptyEnd bool
}

// timer measures the packets of one logical stream, in ticks.
type timer interface {
	// next returns the length of the next packet. It reports false for a
	// packet that cannot be measured.
	next(p []byte) (int64, bool)

	// restart forgets the packet before the next one, as at the start of a
	// stream and after a seek.
	restart()

	// carries reports whether a packet's length depends on the packet
	// before it, so the first packet after a seek has no length of its
	// own. Such a decoder primes on that packet and outputs nothing.
	carries() bool
}

// timerFor builds the timer of a stream from the registered mappings.
func mappingFor(codec media.CodecID) (streamMapping, bool) {
	for _, m := range media.Mappings(Name) {
		if sm, ok := m.(streamMapping); ok && m.Codec() == codec {
			return sm, true
		}
	}
	return nil, false
}

// maxHeaders bounds the header packets of one stream.
const maxHeaders = 4096

// describe implements media.Mapping.Describe for the three mappings.
func describe(m streamMapping, id string, s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != m.Codec() {
		return media.NativeStream{}, nil, fmt.Errorf("ogg: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	headers, err := m.headers(context.Background(), s, s.Metadata, false)
	if err != nil {
		return media.NativeStream{}, nil, err
	}
	return media.NativeStream{ID: id, Headers: headers, Format: s.Format.Clone()}, nil, nil
}

var errBadStream = errors.New("ogg: stream does not match its codec")
