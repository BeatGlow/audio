package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync/atomic"

	"github.com/BeatGlow/audio/internal/pcmmix"
	"github.com/BeatGlow/audio/pcm"
)

const defaultBlockFrames = 256

type blockMixer[T Sample] struct {
	sources []pcm.Source[T]
	sink    pcm.Sink[T]
	format  pcm.Format

	frames    int
	input     pcm.Buffer[T]
	readView  pcm.Buffer[T]
	output    pcm.Buffer[T]
	writeView pcm.Buffer[T]
	mix       pcmmix.Sum[T]
	started   atomic.Bool
}

// NewMixer prepares a worker-driven mix with one fixed PCM format. Sources and
// the sink remain caller-owned. Each mixer runs once. Use PCM
// adapters to change a source or sink's layout, rate, or sample format.
func NewMixer[T Sample](sink pcm.Sink[T], sources ...pcm.Source[T]) (Mixer[T], error) {
	if sink == nil || len(sources) == 0 {
		return nil, errors.New("a mixer requires a sink and at least one source")
	}
	format := sink.PCMFormat()
	if err := pcm.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	for i, src := range sources {
		if src == nil || !format.Equal(src.PCMFormat()) {
			return nil, fmt.Errorf("%w: source %d must match the sink", pcm.ErrFormat, i+1)
		}
	}

	frames := defaultBlockFrames
	if hint, ok := sink.(pcm.BlockSizeHint); ok {
		if preferred := hint.PreferredBlockFrames(); preferred > 0 {
			frames = preferred
		}
	}
	channels := len(format.Layout)
	if frames > math.MaxInt/channels {
		return nil, errors.New("mixer block is too large")
	}
	m := &blockMixer[T]{
		sources: append([]pcm.Source[T](nil), sources...),
		sink:    sink, format: format.Clone(), frames: frames,
		input: planarBuffer[T](channels, frames), output: planarBuffer[T](channels, frames),
		readView: make(pcm.Buffer[T], channels), writeView: make(pcm.Buffer[T], channels),
	}
	m.mix = pcmmix.New[T](format, frames)
	return m, nil
}

func planarBuffer[T Sample](channels, frames int) pcm.Buffer[T] {
	planes := make(pcm.Buffer[T], channels)
	storage := make([]T, channels*frames)
	for ch := range planes {
		planes[ch] = storage[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	return planes
}

func (m *blockMixer[T]) PCMFormat() pcm.Format { return m.format.Clone() }

func (m *blockMixer[T]) Run(ctx context.Context) error {
	if !m.started.CompareAndSwap(false, true) {
		return errors.New("mixer has already run")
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

func (m *blockMixer[T]) readBlock(ctx context.Context, source pcm.Source[T]) (int, error) {
	contextual, interruptible := source.(pcm.ContextSource[T])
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
			return filled, errors.New("invalid PCM source frame count")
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

func (m *blockMixer[T]) writeBlock(ctx context.Context, frames int) error {
	contextual, interruptible := m.sink.(pcm.ContextSink[T])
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
			return errors.New("invalid PCM sink frame count")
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
