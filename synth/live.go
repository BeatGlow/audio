package synth

import (
	"errors"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/midi"
)

const (
	// liveQueueLimit bounds the events waiting for the next ReadFrames.
	liveQueueLimit = 4096
	// liveSysExLimit bounds the system exclusive bytes waiting for the next
	// ReadFrames.
	liveSysExLimit = 1 << 16
	// liveEarly is how far past the latency target an event may map before
	// the clock mapping is rebuilt.
	liveEarly = 250 * time.Millisecond
	// liveLate is how far behind the render position an event may map before
	// the clock mapping is rebuilt.
	liveLate = time.Second
)

// ErrLiveOverflow reports that [Live] dropped a message because the output
// stopped reading and its queue is full.
var ErrLiveOverflow = errors.New("synth: live message queue is full")

// Live feeds a [Renderer] from realtime input, such as a MIDI keyboard. It maps
// the arrival time of each message to an output frame: the message sounds the
// configured latency after it arrived, or at the start of the next rendered
// block when that has passed. Live is an [audio.Source]: read the PCM from it,
// not from the synth.
//
// The mapping assumes the output consumes frames at the nominal rate from the
// first ReadFrames call on. It is rebuilt when a message lands far from where
// the latency target puts it, as after a stall or from clock drift. Frames
// the output has buffered ahead of the speaker add to the latency, so the
// latency is at least the output's buffer depth.
//
// Concurrency: Message, SysEx and Feed may be called from any number of
// goroutines while one goroutine calls ReadFrames. They only append to a
// queue and never wait for rendering. ReadFrames, PCMFormat and Reset are for
// that single output goroutine. Once a Live exists, do not call the methods
// of its synth.
type Live[T audio.Sample] struct {
	// Now returns the current time for the clock mapping. A nil Now selects
	// [time.Now]. Messages must carry times from the same clock. Set it
	// before the first call to a method.
	Now func() time.Time

	synth   *Renderer[T]
	latency time.Duration
	rate    float64

	mu      sync.Mutex // guards pending.
	pending []liveEvent
	bytes   int // system exclusive bytes in pending.

	// Below: owned by the ReadFrames goroutine.
	anchored bool
	anchorAt time.Time
	anchorFr int64
	work     []liveEvent
}

type liveEvent struct {
	at    time.Time
	m     midi.Message
	sysex []byte
}

// NewLive returns a Live feeding s with a latency target. The latency must
// not be negative.
func NewLive[T audio.Sample](s *Renderer[T], latency time.Duration) (*Live[T], error) {
	if s == nil {
		return nil, invalidf("nil synth")
	}
	if latency < 0 {
		return nil, invalidf("negative live latency")
	}
	return &Live[T]{synth: s, latency: latency, rate: float64(s.format.RateHz)}, nil
}

// PCMFormat returns the output format of the synth.
func (l *Live[T]) PCMFormat() audio.Format { return l.synth.PCMFormat() }

func (l *Live[T]) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Message queues a channel voice message that arrived at the given time.
// System common and system realtime messages are ignored. It returns an
// error for an invalid channel message and [ErrLiveOverflow] when the queue
// is full.
func (l *Live[T]) Message(at time.Time, m midi.Message) error {
	if !m.Valid() {
		return invalidMessage(m)
	}
	if !m.IsChannel() {
		return nil
	}
	return l.push(liveEvent{at: at, m: m})
}

// SysEx queues a complete system exclusive message, 0xF0 to 0xF7, that
// arrived at the given time. The data is copied. See [Renderer.ScheduleSysEx]
// for the messages the synth acts on.
func (l *Live[T]) SysEx(at time.Time, data []byte) error {
	if err := validateSysEx(data); err != nil {
		return err
	}
	return l.push(liveEvent{at: at, sysex: slices.Clone(data)})
}

// Feed queues an item read by a [midi.ArrivalReader]. An item with an error is
// ignored; the caller handles it.
func (l *Live[T]) Feed(e midi.Arrival) error {
	switch {
	case e.Err != nil:
		return nil
	case e.SysEx != nil:
		return l.SysEx(e.Time, e.SysEx)
	}
	return l.Message(e.Time, e.Message)
}

func (l *Live[T]) push(e liveEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pending) >= liveQueueLimit || l.bytes+len(e.sysex) > liveSysExLimit {
		return ErrLiveOverflow
	}
	l.bytes += len(e.sysex)
	l.pending = append(l.pending, e)
	return nil
}

// ReadFrames schedules the queued messages and renders the next frames. It
// never returns io.EOF.
func (l *Live[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	s := l.synth
	if !l.anchored {
		l.anchored, l.anchorAt, l.anchorFr = true, l.now(), s.frame
	}
	l.mu.Lock()
	l.work = append(l.work[:0], l.pending...)
	clear(l.pending)
	l.pending, l.bytes = l.pending[:0], 0
	l.mu.Unlock()
	defer clear(l.work)

	// Producers on several goroutines may enqueue out of arrival order.
	slices.SortStableFunc(l.work, func(a, b liveEvent) int { return a.at.Compare(b.at) })
	for i := range l.work {
		e := &l.work[i]
		frame := l.frameFor(e.at, i == 0)
		var err error
		if e.sysex != nil {
			err = s.ScheduleSysEx(frame, e.sysex)
		} else {
			err = s.Schedule(frame, e.m)
		}
		if err != nil {
			return 0, err
		}
	}
	return s.ReadFrames(dst)
}

// frameFor maps an arrival time to an output frame that Schedule accepts: not
// before the render position and not before the last scheduled frame. Only
// the earliest event of a batch, first, may rebuild the clock mapping, so the
// events of a burst after a stall keep their spacing.
func (l *Live[T]) frameFor(at time.Time, first bool) int64 {
	s := l.synth
	floor := max(s.frame, s.last)
	latency := int64(math.Round(l.latency.Seconds() * l.rate))
	frame := l.anchorFr + int64(math.Round(at.Sub(l.anchorAt).Seconds()*l.rate)) + latency
	early := int64(liveEarly.Seconds() * l.rate)
	late := int64(liveLate.Seconds() * l.rate)
	if first && (frame > s.frame+latency+early || frame < s.frame-late) {
		// Rebuild the mapping so that this message sounds one latency after
		// the render position.
		l.anchorAt, l.anchorFr = at, s.frame
		frame = s.frame + latency
	}
	return max(frame, floor)
}

// Reset silences every voice, drops queued messages and restores the synth
// defaults and frame zero. The clock mapping restarts at the next ReadFrames.
func (l *Live[T]) Reset() {
	l.mu.Lock()
	clear(l.pending)
	l.pending, l.bytes = l.pending[:0], 0
	l.mu.Unlock()
	l.synth.Reset()
	l.anchored = false
}
