package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync/atomic"

	"github.com/BeatGlow/audio/dsp"
)

const defaultBlockFrames = 256

// Mixer runs a fixed group of PCM sources into a sink. Construct it with NewMixer.
type Mixer[T Sample] struct {
	sources []Source[T]
	sink    Sink[T]
	format  Format

	frames    int
	input     Buffer[T]
	readView  Buffer[T]
	output    Buffer[T]
	writeView Buffer[T]
	mix       dsp.MixBuffer[T]
	started   atomic.Bool
}

// NewMixer prepares a mix with one fixed PCM format. Sources and
// the sink remain caller-owned. Each mixer runs once. Use PCM
// adapters to change a source or sink's layout, rate, or sample format.
func NewMixer[T Sample](sink Sink[T], sources ...Source[T]) (*Mixer[T], error) {
	if sink == nil || len(sources) == 0 {
		return nil, errors.New("audio: a mixer requires a sink and at least one source")
	}
	format := sink.PCMFormat()
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	for i, src := range sources {
		if src == nil || !format.Equal(src.PCMFormat()) {
			return nil, fmt.Errorf("%w: source %d must match the sink", ErrFormat, i+1)
		}
	}

	frames := defaultBlockFrames
	if hint, ok := sink.(BlockSizeHint); ok {
		if preferred := hint.PreferredBlockFrames(); preferred > 0 {
			frames = preferred
		}
	}
	channels := len(format.Layout)
	if frames > math.MaxInt/channels {
		return nil, errors.New("audio: mixer block is too large")
	}
	m := &Mixer[T]{
		sources:   append([]Source[T](nil), sources...),
		sink:      sink,
		format:    format.Clone(),
		frames:    frames,
		input:     planarBuffer[T](channels, frames),
		output:    planarBuffer[T](channels, frames),
		readView:  make(Buffer[T], channels),
		writeView: make(Buffer[T], channels),
	}
	m.mix = dsp.NewMixBuffer[T](len(format.Layout), frames, format.Encoding.Bits)
	return m, nil
}

func planarBuffer[T Sample](channels, frames int) Buffer[T] {
	planes := make(Buffer[T], channels)
	storage := make([]T, channels*frames)
	for ch := range planes {
		planes[ch] = storage[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	return planes
}

// PCMFormat returns a copy of the format shared by the sources and sink.
func (m *Mixer[T]) PCMFormat() Format { return m.format.Clone() }

// Run mixes until the sources finish, an operation fails, or ctx is
// canceled. Each mixer can run once. Cancellation observed after I/O takes
// precedence over its result. Run drops any block it has yet to write.
//
// Run calls context-aware methods when endpoints implement them. The caller
// must arrange to unblock plain endpoints. The caller also owns endpoint
// draining and closing. A nil context returns [ErrNilContext].
func (m *Mixer[T]) Run(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if !m.started.CompareAndSwap(false, true) {
		return errors.New("audio: mixer has already run")
	}
	for len(m.sources) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.mix.Reset()
		frames := 0
		active := m.sources[:0]
		for _, source := range m.sources {
			n, err := m.readBlock(ctx, source)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			m.mix.Add(m.input, n)
			frames = max(frames, n)
			if err == nil {
				active = append(active, source)
			}
		}
		clear(m.sources[len(active):])
		m.sources = active
		m.mix.Render(m.output, frames)
		if err := m.writeBlock(ctx, frames); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (m *Mixer[T]) readBlock(ctx context.Context, source Source[T]) (int, error) {
	contextual, interruptible := source.(ContextSource[T])
	for filled := 0; ; {
		if err := ctx.Err(); err != nil {
			return filled, err
		}
		for ch := range m.readView {
			m.readView[ch] = m.input[ch][filled:]
		}
		var n int
		var err error
		if interruptible {
			n, err = contextual.ReadFramesContext(ctx, m.readView)
		} else {
			n, err = source.ReadFrames(m.readView)
		}
		if canceled := ctx.Err(); canceled != nil {
			return filled, canceled
		}
		if n < 0 || n > m.frames-filled {
			return filled, errors.New("audio: invalid PCM source frame count")
		}
		filled += n
		if err != nil || filled == m.frames {
			return filled, err
		}
		if n == 0 {
			return filled, io.ErrNoProgress
		}
	}
}

func (m *Mixer[T]) writeBlock(ctx context.Context, frames int) error {
	contextual, interruptible := m.sink.(ContextSink[T])
	for written := 0; written < frames; {
		if err := ctx.Err(); err != nil {
			return err
		}
		for ch := range m.writeView {
			m.writeView[ch] = m.output[ch][written:frames:frames]
		}
		var n int
		var err error
		if interruptible {
			n, err = contextual.WriteFramesContext(ctx, m.writeView)
		} else {
			n, err = m.sink.WriteFrames(m.writeView)
		}
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if n < 0 || n > frames-written {
			return errors.New("audio: invalid PCM sink frame count")
		}
		written += n
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}
