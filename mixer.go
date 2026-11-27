package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync/atomic"
)

const defaultBlockFrames = 256

type blockMixer[T Sample] struct {
	sources []Source[T]
	sink    Sink[T]
	format  PCMFormat

	frames    int
	input     Buffer[T]
	readView  Buffer[T]
	output    Buffer[T]
	writeView Buffer[T]
	floatSum  []float64
	intSum    []int64
	midpoint  int64
	intMin    int64
	intMax    int64
	started   atomic.Bool
}

// NewMixer prepares a worker-driven mix with one fixed PCM format. Sources and
// the sink remain caller-owned. Each mixer runs once. Use PCM
// adapters to change a source or sink's layout, rate, or sample format.
func NewMixer[T Sample](sink Sink[T], sources ...Source[T]) (Mixer[T], error) {
	if sink == nil || len(sources) == 0 {
		return nil, errors.New("a mixer requires a sink and at least one source")
	}
	format := sink.PCMFormat()
	if err := ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	for i, src := range sources {
		if src == nil || !format.Equal(src.PCMFormat()) {
			return nil, fmt.Errorf("%w: source %d must match the sink", ErrPCMFormat, i+1)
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
		return nil, errors.New("mixer block is too large")
	}
	size := frames * channels
	m := &blockMixer[T]{
		sources: append([]Source[T](nil), sources...),
		sink:    sink, format: format.Clone(), frames: frames,
		input: planarBuffer[T](channels, frames), output: planarBuffer[T](channels, frames),
		readView: make(Buffer[T], channels), writeView: make(Buffer[T], channels),
	}
	if format.Encoding.Kind == FloatPCM {
		m.floatSum = make([]float64, size)
	} else {
		m.intSum = make([]int64, size)
		half := int64(1) << (format.Encoding.Bits - 1)
		m.intMin, m.intMax = -half, half-1
		if format.Encoding.Kind == UnsignedPCM {
			m.midpoint = half
		}
	}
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

func (m *blockMixer[T]) PCMFormat() PCMFormat { return m.format.Clone() }

func (m *blockMixer[T]) Run(ctx context.Context) error {
	if !m.started.CompareAndSwap(false, true) {
		return errors.New("mixer has already run")
	}
	for len(m.sources) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		clear(m.floatSum)
		clear(m.intSum)
		frames := 0
		active := m.sources[:0]
		for _, source := range m.sources {
			n, err := m.readBlock(ctx, source)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			m.accumulate(n)
			frames = max(frames, n)
			if err == nil {
				active = append(active, source)
			}
		}
		clear(m.sources[len(active):])
		m.sources = active
		m.render(frames)
		if err := m.writeBlock(ctx, frames); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (m *blockMixer[T]) readBlock(ctx context.Context, source Source[T]) (int, error) {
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

func (m *blockMixer[T]) accumulate(frames int) {
	if m.floatSum != nil {
		for ch, plane := range m.input {
			sum := m.floatSum[ch*m.frames:][:frames]
			for i, sample := range plane[:frames] {
				sum[i] += float64(sample)
			}
		}
		return
	}
	for ch, plane := range m.input {
		sum := m.intSum[ch*m.frames:][:frames]
		for i, sample := range plane[:frames] {
			sum[i] += int64(sample) - m.midpoint
		}
	}
}

func (m *blockMixer[T]) render(frames int) {
	if m.floatSum != nil {
		for ch, plane := range m.output {
			sum := m.floatSum[ch*m.frames:][:frames]
			for i, value := range sum {
				if math.IsNaN(value) {
					value = 0
				}
				plane[i] = T(max(-1, min(1, value)))
			}
		}
		return
	}
	for ch, plane := range m.output {
		sum := m.intSum[ch*m.frames:][:frames]
		for i, value := range sum {
			plane[i] = T(max(m.intMin, min(m.intMax, value)) + m.midpoint)
		}
	}
}

func (m *blockMixer[T]) writeBlock(ctx context.Context, frames int) error {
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
