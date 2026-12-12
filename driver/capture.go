package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/BeatGlow/audio"
)

// ErrCaptureUnsupported reports that the host has no supported capture
// backend.
var ErrCaptureUnsupported = errors.New("driver: capture is unsupported on this platform")

// CaptureInput describes an input that can be selected for capture.
type CaptureInput struct {
	ID      string // Pass to [OpenCapture].
	Name    string
	Default bool
}

// ListCaptureInputs reports the inputs exposed by the platform. On Linux, the
// list includes ALSA PCM names and configured plugins, such as a loopback or a
// sound server monitor.
func ListCaptureInputs(ctx context.Context) ([]CaptureInput, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	inputs, err := listCaptureInputs(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(inputs, func(a, b CaptureInput) int {
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return inputs, nil
}

// captureStream is an input opened by a platform backend.
type captureStream interface {
	// PCMFormat is the format the device opened, which may differ from the
	// requested one in rate, layout or encoding.
	PCMFormat() audio.Format
	// Source is an [audio.ContextSource] of int16, int32 or float32, by the
	// encoding. A read blocks until frames arrive or ctx ends.
	Source() any
	// Dropped counts the frames discarded so far because the reader fell
	// behind, see [Capture.Dropped].
	Dropped() int64
	Close() error
}

// openCaptureStream opens id on the platform. Tests replace it.
var openCaptureStream = platformCapture

// Capture reads PCM from an input device. It is an [audio.ContextSource].
//
// The device keeps recording while nobody reads. When the reader falls behind
// by more than the device buffer, Capture discards the oldest frames and
// continues with the newest audio, so a read never returns audio older than
// one buffer. [Capture.Dropped] counts the frames discarded, as a lower bound. This is the only
// policy: capture is meant for live use such as a level meter or visualizer.
//
// Methods are safe to call from another goroutine, except that reads must not
// run concurrently with each other.
type Capture[T audio.Sample] struct {
	mu     sync.Mutex
	stream captureStream
	source audio.Source[T]
	format audio.Format
	closed bool
}

// OpenCapture opens the input id, as listed by [ListCaptureInputs], in format
// or the closest format the device offers. A zero RateHz or an empty Layout
// takes the device default, and a zero Encoding asks for T. The device may
// open another rate, layout or encoding: [Capture.PCMFormat] reports the
// rate and layout, and reads convert the device encoding to T. ctx bounds
// only the open.
func OpenCapture[T audio.Sample](ctx context.Context, id string, format audio.Format) (*Capture[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if format.Encoding == (audio.Encoding{}) {
		format.Encoding = audio.NaturalEncoding[T]()
	}
	s, err := openCaptureStream(ctx, id, format)
	if err != nil {
		return nil, err
	}
	src, err := captureSource[T](s)
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return &Capture[T]{stream: s, source: src, format: src.PCMFormat()}, nil
}

// captureSource converts the stream's native source to T.
func captureSource[T audio.Sample](s captureStream) (audio.Source[T], error) {
	encoding := audio.NaturalEncoding[T]()
	switch native := s.Source().(type) {
	case audio.Source[T]:
		return native, nil
	case audio.Source[int16]:
		return audio.ConvertSource[T](native, encoding)
	case audio.Source[int32]:
		return audio.ConvertSource[T](native, encoding)
	case audio.Source[float32]:
		return audio.ConvertSource[T](native, encoding)
	}
	return nil, fmt.Errorf("%w: capture backend returned %T", audio.ErrFormat, s.Source())
}

// PCMFormat reports the format of the frames ReadFrames returns: the rate
// and layout the device opened, and the encoding of T, which may differ from
// the encoding the device opened, since reads convert it.
func (c *Capture[T]) PCMFormat() audio.Format { return c.format.Clone() }

// ReadFrames reads recorded frames into dst. It blocks until at least one
// frame is available. After Close it returns [io.EOF].
func (c *Capture[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	return c.ReadFramesContext(context.Background(), dst)
}

// ReadFramesContext is ReadFrames that also returns when ctx ends, with
// context.Cause(ctx).
func (c *Capture[T]) ReadFramesContext(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, audio.ErrNilContext
	}
	if cs, ok := c.source.(audio.ContextSource[T]); ok {
		return cs.ReadFramesContext(ctx, dst)
	}
	if err := context.Cause(ctx); err != nil {
		return 0, err
	}
	return c.source.ReadFrames(dst)
}

// Dropped reports the frames discarded so far because reads fell behind the
// device. It is a lower bound. After an ALSA overrun the device does not
// report how many frames it lost, so Dropped adds only one buffer, about 80
// ms of audio, however long the stall: a stall of several seconds can
// undercount by orders of magnitude. Core Audio counts exactly.
func (c *Capture[T]) Dropped() int64 { return c.stream.Dropped() }

// Close stops recording and releases the device. A blocked read returns.
func (c *Capture[T]) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.stream.Close()
}
