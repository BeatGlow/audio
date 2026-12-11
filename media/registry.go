package media

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

// Errors shared by containers, codecs and the reader and writer.
var (
	// ErrUnsupported reports that no registered container, codec or sequencer
	// handles the input, or that the stream uses a feature the decoder lacks.
	ErrUnsupported = errors.New("media: unsupported format")

	// ErrCorrupt reports input that is malformed or truncated in a way the
	// format forbids. I/O errors from the underlying reader do not match it.
	ErrCorrupt = errors.New("media: corrupt data")

	// ErrSeekRequired reports a format that needs a seekable input or
	// destination.
	ErrSeekRequired = errors.New("media: random access required")

	// ErrFrameCount reports that the frames written differ from the count
	// declared with WithFrameCount.
	ErrFrameCount = errors.New("media: frame count mismatch")

	// ErrUnsupportedOption reports a writer setting, such as metadata, that the
	// codec or container cannot apply.
	ErrUnsupportedOption = errors.New("media: unsupported option")

	// ErrAborted reports that a Writer was aborted before it finished.
	ErrAborted = errors.New("media: writer aborted")

	// ErrNesting reports nested containers deeper than the limit.
	ErrNesting = errors.New("media: too many nested containers")

	// ErrTrackSelectionUnsupported reports WithTrack on a container that has
	// no programs.
	ErrTrackSelectionUnsupported = errors.New("media: track selection unsupported")

	// ErrPacketLimit reports a read that would pass the limit set by
	// WithPacketLimit.
	ErrPacketLimit = errors.New("media: packet limit exceeded")

	// ErrNoAudio reports a recognized container that holds no audio stream or
	// audio data yet: the header ends before the audio, or the bytes where it
	// should be are zero, as in a file that is still being written or copied.
	// Retry such a file later. A header cut short by the end of the input
	// reports io.ErrUnexpectedEOF instead, which is also worth a retry.
	// ErrUnsupported and ErrCorrupt describe files that will not change.
	ErrNoAudio = errors.New("media: no audio data")
)

// marked is an error with its own message that also matches a shared sentinel.
type marked struct {
	err      error
	sentinel error
}

func (m *marked) Error() string   { return m.err.Error() }
func (m *marked) Unwrap() []error { return []error{m.err, m.sentinel} }

// Unsupportedf formats like fmt.Errorf and returns an error that also matches
// ErrUnsupported with errors.Is. The message is exactly the formatted text.
// Use %w to keep a cause in the chain.
func Unsupportedf(format string, args ...any) error {
	return &marked{err: fmt.Errorf(format, args...), sentinel: ErrUnsupported}
}

// Corruptf formats like fmt.Errorf and returns an error that also matches
// ErrCorrupt with errors.Is. The message is exactly the formatted text.
func Corruptf(format string, args ...any) error {
	return &marked{err: fmt.Errorf(format, args...), sentinel: ErrCorrupt}
}

var registry struct {
	sync.RWMutex
	containers []Container
	codecs     []Codec
	mappings   []Mapping
	sequencers []Sequencer
}

// RegisterContainer adds a container. It panics on a duplicate name.
func RegisterContainer(c Container) {
	registry.Lock()
	defer registry.Unlock()
	for _, old := range registry.containers {
		if old.Name() == c.Name() {
			panic("media: duplicate container " + c.Name())
		}
	}
	registry.containers = append(registry.containers, c)
}

// RegisterCodec adds a codec. It panics on a duplicate ID.
func RegisterCodec(c Codec) {
	registry.Lock()
	defer registry.Unlock()
	for _, old := range registry.codecs {
		if old.ID() == c.ID() {
			panic("media: duplicate codec " + string(c.ID()))
		}
	}
	registry.codecs = append(registry.codecs, c)
}

// RegisterMapping adds a mapping. It panics on a duplicate container and
// codec pair.
func RegisterMapping(m Mapping) {
	registry.Lock()
	defer registry.Unlock()
	for _, old := range registry.mappings {
		if old.Container() == m.Container() && old.Codec() == m.Codec() {
			panic("media: duplicate mapping " + m.Container() + "/" + string(m.Codec()))
		}
	}
	registry.mappings = append(registry.mappings, m)
}

// RegisterSequencer adds a sequencer. It panics on a duplicate name.
func RegisterSequencer(t Sequencer) {
	registry.Lock()
	defer registry.Unlock()
	for _, old := range registry.sequencers {
		if old.Name() == t.Name() {
			panic("media: duplicate sequencer " + t.Name())
		}
	}
	registry.sequencers = append(registry.sequencers, t)
}

// Containers returns the registered containers in registration order.
func Containers() []Container {
	registry.RLock()
	defer registry.RUnlock()
	return slices.Clone(registry.containers)
}

// Codecs returns the registered codecs in registration order.
func Codecs() []Codec {
	registry.RLock()
	defer registry.RUnlock()
	return slices.Clone(registry.codecs)
}

// Mappings returns the mappings registered for a container, in
// registration order.
func Mappings(container string) []Mapping {
	registry.RLock()
	defer registry.RUnlock()
	var found []Mapping
	for _, m := range registry.mappings {
		if m.Container() == container {
			found = append(found, m)
		}
	}
	return found
}

// Sequencers returns the registered sequencers in registration order.
func Sequencers() []Sequencer {
	registry.RLock()
	defer registry.RUnlock()
	return slices.Clone(registry.sequencers)
}

// LookupCodec returns the registered codec with the ID.
func LookupCodec(id CodecID) (Codec, bool) {
	registry.RLock()
	defer registry.RUnlock()
	for _, c := range registry.codecs {
		if c.ID() == id {
			return c, true
		}
	}
	return nil, false
}

// Identify asks the container's mappings, in registration order, to
// identify a native stream. It calls them outside the registry lock.
func Identify(container string, native NativeStream) (Stream, Match) {
	best := NoMatch
	var stream Stream
	for _, m := range Mappings(container) {
		s, match := m.Identify(native)
		if match == Matched {
			return s, Matched
		}
		if match == NeedMore {
			best = NeedMore
		}
	}
	if best == NoMatch {
		stream = Stream{NativeID: native.ID, Format: native.Format, TimeBase: native.Format.RateHz, Frames: NoTime}
	}
	return stream, best
}
