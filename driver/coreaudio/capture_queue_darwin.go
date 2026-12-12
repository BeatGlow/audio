//go:build !ios

package coreaudio

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/BeatGlow/audio"
)

// frameQueue is a bounded FIFO of interleaved frames between the audio queue
// callback (one producer) and a reader. It never blocks the producer: when a
// push does not fit, the oldest frames are discarded and counted, so the
// reader always sees the newest audio.
type frameQueue[T audio.Sample] struct {
	mu       sync.Mutex
	data     []T // Ring of capacity*channels samples.
	channels int
	capacity int // In frames.
	head     int // Frame index of the oldest frame.
	frames   int // Frames held.
	dropped  int64
	err      error // Set by close; every read returns it.
	notify   chan struct{}
}

func newFrameQueue[T audio.Sample](channels, capacity int) *frameQueue[T] {
	return &frameQueue[T]{
		data:     make([]T, channels*capacity),
		channels: channels,
		capacity: capacity,
		notify:   make(chan struct{}, 1),
	}
}

// push appends interleaved samples, dropping the oldest frames that do not
// fit. A trailing partial frame is ignored.
func (q *frameQueue[T]) push(samples []T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return
	}
	frames := len(samples) / q.channels
	samples = samples[:frames*q.channels]
	if frames > q.capacity {
		q.dropped += int64(frames - q.capacity)
		samples = samples[(frames-q.capacity)*q.channels:]
		frames = q.capacity
	}
	if over := q.frames + frames - q.capacity; over > 0 {
		q.head = (q.head + over) % q.capacity
		q.frames -= over
		q.dropped += int64(over)
	}
	tail := (q.head + q.frames) % q.capacity
	n := copy(q.data[tail*q.channels:], samples)
	copy(q.data, samples[n:])
	q.frames += frames
	if frames > 0 {
		select {
		case q.notify <- struct{}{}:
		default:
		}
	}
}

// pop moves up to dst.Frames() frames into dst, oldest first. It returns the
// queue error once closed, even with frames left, so Close ends reads at once.
func (q *frameQueue[T]) pop(dst audio.Buffer[T]) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return 0, q.err
	}
	n := min(dst.Frames(), q.frames)
	for i := range n {
		base := ((q.head + i) % q.capacity) * q.channels
		for ch := range q.channels {
			dst[ch][i] = q.data[base+ch]
		}
	}
	q.head = (q.head + n) % q.capacity
	q.frames -= n
	return n, nil
}

// read blocks until a frame is available, ctx ends or the queue closes.
func (q *frameQueue[T]) read(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	if len(dst) != q.channels {
		return 0, fmt.Errorf("%w: capture received %d planes, expected %d", audio.ErrFormat, len(dst), q.channels)
	}
	if err := context.Cause(ctx); err != nil {
		return 0, err
	}
	if dst.Frames() == 0 {
		return 0, nil
	}
	for {
		n, err := q.pop(dst)
		if n > 0 || err != nil {
			return n, err
		}
		select {
		case <-ctx.Done():
			return 0, context.Cause(ctx)
		case <-q.notify:
		}
	}
}

// close ends the queue; reads return err, or io.EOF when err is nil.
func (q *frameQueue[T]) close(err error) {
	if err == nil {
		err = io.EOF
	}
	q.mu.Lock()
	if q.err == nil {
		q.err = err
	}
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *frameQueue[T]) droppedFrames() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}
