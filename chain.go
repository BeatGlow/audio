package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"sync"
)

// ErrFormatChanged is returned once by a following [Chain] between the last
// frame of a source and the first frame of the next source, when the next
// source has another format. It carries no frames.
var ErrFormatChanged = errors.New("audio: PCM format changed")

var errChainEnded = errors.New("audio: chain has ended")

// ChainOptions configures [NewChain].
type ChainOptions[T Sample] struct {
	// Format fixes the output format when RateHz > 0. Every source is
	// converted to its encoding and layout with [ConvertSource] and
	// [ConvertLayout], and resampled to its rate. A source that needs
	// resampling must have a rate of at least 8000 Hz, and so must the output
	// rate. With the zero Format the chain follows the first source's format.
	Format Format

	// Next supplies a source when the queue is empty and the current source
	// has reached EOF. A nil source with a nil error ends the chain. An error
	// is returned by the read that called Next, and the next read calls Next
	// again.
	Next func() (Source[T], error)

	// CrossfadeFrames overlaps consecutive sources by this many output
	// frames with an equal-power curve. Zero joins them gaplessly. An
	// overlap never exceeds the length of the outgoing source.
	CrossfadeFrames int
}

// ChainBoundary marks where a source starts in the output.
type ChainBoundary struct {
	// Index is the position of the source in chain order, from 0. It counts
	// the initial sources, appended sources and sources from Next.
	Index int
	// Frame is the first output frame that belongs to the source: the frame
	// whose centre is the first at or after the source's start time. It
	// counts frames delivered since the chain began, across format changes.
	// In a crossfade it is the first frame of the overlap.
	Frame int64
}

type chainItem[T Sample] struct {
	src    Source[T]
	format Format
}

// Chain plays sources one after another as one PCM stream, joined without a
// gap or with an equal-power crossfade.
//
// With a fixed [ChainOptions.Format], every source is converted to the output
// format and the stream never changes format. Sources at another rate are
// resampled with a band-limited kernel. At a cut between two sources, the
// samples near the cut use the kernel with the lower cutoff of the two, so
// the halves of one signal join without a step: two sources at the same rate
// are resampled as one continuous signal. A source at the output rate is
// copied sample for sample, but its start moves to the nearest whole output
// frame, which shifts it by at most half an output frame. A source ends where
// its length says it does, and the first source starts at time zero.
//
// Times refer to the centre of a frame. Output frame k holds the signal at
// (k + 1/2) / R seconds for an output rate of R Hz, and sample n of a source
// at r Hz sits at the source's start time plus (n + 1/2) / r seconds. A
// reference signal for a resampled source is therefore taken at those
// centres, not at k / R. The chain resamples with its own kernel, not with
// [ResampleSource], which aligns frame starts instead.
//
// Without a fixed format, the chain follows the format of the first source.
// Sources of the same format join exactly. When the next source has another
// format, ReadFrames returns every frame of the old format, then (0,
// [ErrFormatChanged]) once. PCMFormat then reports the new format and reads
// continue. The chain never crossfades across a format change.
//
// A fixed-format chain reads ahead of the frames it returns by about 25
// milliseconds of the current source, so that it can pick the kernel for the
// cut before the cut is known. A crossfading chain reads ahead by the
// crossfade length. Reads of the sources are sequential and happen inside
// ReadFrames.
//
// After the chain returns [io.EOF] it stays ended and Append returns an
// error. The chain ends when the current source reaches EOF with nothing
// queued and Next nil or returning nil. A source error other than [io.EOF] is
// returned with the frames before it, and the chain does not skip the
// source. The next read reads it again. Frames within the read-ahead of the
// failure follow once the source delivers more or ends.
//
// ReadFrames, ReadFramesContext and PCMFormat belong to one reader goroutine.
// Append, Position, Current and TakeBoundaries are safe from any goroutine.
type Chain[T Sample] struct {
	fixed  bool
	target Format
	next   func() (Source[T], error)

	mu     sync.Mutex
	format Format
	queue  []chainItem[T]
	marks  []ChainBoundary // boundaries at or after the last delivered frame
	taken  []ChainBoundary // boundaries not yet drained
	pos    int64
	cur    int
	ended  bool

	// Reader goroutine only.
	e        chainEngine[T]
	started  int
	changeTo *chainItem[T]
	eof      bool
}

var (
	_ Source[int16]        = (*Chain[int16])(nil)
	_ ContextSource[int16] = (*Chain[int16])(nil)
)

// NewChain returns a chain that plays sources in order. A fixed format may
// start with no sources. A following chain needs at least one.
func NewChain[T Sample](opts ChainOptions[T], sources ...Source[T]) (*Chain[T], error) {
	if opts.CrossfadeFrames < 0 {
		return nil, fmt.Errorf("%w: negative crossfade length %d", ErrFormat, opts.CrossfadeFrames)
	}
	c := &Chain[T]{
		fixed: opts.Format.RateHz > 0,
		next:  opts.Next,
		cur:   -1,
	}
	if c.fixed {
		if err := ValidateFormat[T](opts.Format); err != nil {
			return nil, err
		}
		c.target = opts.Format.Clone()
		c.format = c.target
	} else if opts.Format.RateHz != 0 || len(opts.Format.Layout) != 0 || opts.Format.Encoding != (Encoding{}) {
		return nil, fmt.Errorf("%w: a chain format needs a positive sample rate", ErrFormat)
	}
	items := make([]chainItem[T], 0, len(sources))
	for _, src := range sources {
		item, err := c.prepare(src)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if !c.fixed {
		if len(items) == 0 {
			return nil, fmt.Errorf("%w: a following chain needs a first source", ErrFormat)
		}
		c.format = items[0].format
	}
	c.e.fixed, c.e.cf = c.fixed, opts.CrossfadeFrames
	c.e.reset(c.format, 0)
	if len(items) > 0 {
		c.start(items[0])
		c.queue = items[1:]
	}
	return c, nil
}

// prepare validates src and converts it to the fixed output format.
func (c *Chain[T]) prepare(src Source[T]) (chainItem[T], error) {
	if src == nil {
		return chainItem[T]{}, fmt.Errorf("%w: chain source is nil", ErrFormat)
	}
	format := src.PCMFormat().Clone()
	if err := ValidateFormat[T](format); err != nil {
		return chainItem[T]{}, err
	}
	if c.fixed {
		var err error
		if format.Encoding != c.target.Encoding {
			if src, err = ConvertSource[T](src, c.target.Encoding); err != nil {
				return chainItem[T]{}, err
			}
		}
		if !slices.Equal(format.Layout, c.target.Layout) {
			if src, err = ConvertLayout(src, c.target.Layout); err != nil {
				return chainItem[T]{}, err
			}
		}
		format = src.PCMFormat().Clone()
		if format.RateHz != c.target.RateHz && min(format.RateHz, c.target.RateHz) < chainMinRateHz {
			return chainItem[T]{}, fmt.Errorf("%w: cannot resample %d Hz to %d Hz, the lower rate must be at least %d Hz",
				ErrFormat, format.RateHz, c.target.RateHz, chainMinRateHz)
		}
	}
	return chainItem[T]{src: src, format: format}, nil
}

// PCMFormat returns the format of the frames the next read delivers.
func (c *Chain[T]) PCMFormat() Format {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.format.Clone()
}

// Append queues sources behind the current ones. It converts them first and
// queues none of them if one is invalid. It returns an error once the chain
// has ended.
func (c *Chain[T]) Append(sources ...Source[T]) error {
	items := make([]chainItem[T], 0, len(sources))
	for _, src := range sources {
		item, err := c.prepare(src)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return errChainEnded
	}
	c.queue = append(c.queue, items...)
	return nil
}

// Position returns the number of output frames delivered by reads so far.
func (c *Chain[T]) Position() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pos
}

// Current returns the index of the source that owns the last delivered frame,
// or -1 before the first frame.
func (c *Chain[T]) Current() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

// TakeBoundaries returns the boundaries of sources that have started since
// the last call, in order, and forgets them. A boundary can be known before
// its frame is delivered, by up to the read-ahead. The first source starts at
// time zero, so it reports {Index: 0, Frame: 0}.
func (c *Chain[T]) TakeBoundaries() []ChainBoundary {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.taken
	c.taken = nil
	return out
}

// ReadFrames fills dst with as many frames as it can, stopping early only at
// an error, at the end, or before a format change. A buffer with no frames
// returns (0, nil). A buffer with the wrong channel count returns [ErrFormat].
func (c *Chain[T]) ReadFrames(dst Buffer[T]) (int, error) {
	return c.read(context.Background(), dst)
}

// ReadFramesContext is ReadFrames with cancellation. It checks ctx between
// reads of the sources and passes it to sources that implement
// [ContextSource]. A canceled read keeps its state and can be repeated. It
// returns [ErrNilContext] for a nil context.
func (c *Chain[T]) ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, ErrNilContext
	}
	return c.read(ctx, dst)
}

func (c *Chain[T]) read(ctx context.Context, dst Buffer[T]) (written int, err error) {
	if c.eof {
		return 0, io.EOF
	}
	e := &c.e
	if dst.Channels() != e.channels {
		return 0, fmt.Errorf("%w: chain buffer has wrong channel count", ErrFormat)
	}
	frames := dst.Frames()
	if frames == 0 {
		return 0, nil
	}
	defer func() { c.commit(written) }()
	var stepErr error
	for {
		if n := int(min(e.ready(), int64(frames-written))); n > 0 {
			e.emit(dst, written, n)
			written += n
			continue
		}
		if e.final && e.ready() == 0 {
			c.eof = true
			return written, io.EOF
		}
		if stepErr != nil || written == frames {
			return written, stepErr
		}
		if e.changing {
			if written > 0 {
				return written, nil
			}
			return 0, c.switchFormat()
		}
		if err := ctx.Err(); err != nil {
			return written, err
		}
		stepErr = c.step(ctx)
	}
}

// commit records delivered frames.
func (c *Chain[T]) commit(n int) {
	if n == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pos += int64(n)
	for len(c.marks) > 1 && c.marks[1].Frame < c.pos {
		c.marks = c.marks[1:]
	}
	if len(c.marks) > 0 && c.marks[0].Frame < c.pos {
		c.cur = c.marks[0].Index
	}
}

// start begins the first segment of an epoch.
func (c *Chain[T]) start(item chainItem[T]) {
	seg := c.e.newSegment(item.src, item.format.RateHz, new(big.Rat))
	c.e.cur = seg
	c.register(seg)
}

func (c *Chain[T]) register(seg *chainSegment[T]) {
	b := ChainBoundary{Index: c.started, Frame: c.e.epochBase + seg.bound}
	seg.index = b.Index
	c.started++
	c.mu.Lock()
	c.marks = append(c.marks, b)
	c.taken = append(c.taken, b)
	c.mu.Unlock()
}

// switchFormat starts the epoch of the pending source in its own format.
func (c *Chain[T]) switchFormat() error {
	item := *c.changeTo
	c.changeTo = nil
	epochBase := c.e.epochBase + c.e.endFrame
	c.mu.Lock()
	c.format = item.format.Clone()
	c.mu.Unlock()
	c.e.reset(item.format, epochBase)
	c.start(item)
	return ErrFormatChanged
}

// takeNext returns the next source from the queue or from Next. It reports
// false and ends the chain when there is none.
func (c *Chain[T]) takeNext() (chainItem[T], bool, error) {
	c.mu.Lock()
	if item, ok := c.popLocked(); ok {
		c.mu.Unlock()
		return item, true, nil
	}
	if c.next == nil {
		c.ended = true
		c.mu.Unlock()
		return chainItem[T]{}, false, nil
	}
	c.mu.Unlock()
	src, err := c.next()
	if err != nil {
		return chainItem[T]{}, false, err
	}
	if src == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if item, ok := c.popLocked(); ok {
			return item, true, nil
		}
		c.ended = true
		return chainItem[T]{}, false, nil
	}
	item, err := c.prepare(src)
	return item, err == nil, err
}

func (c *Chain[T]) popLocked() (chainItem[T], bool) {
	if len(c.queue) == 0 {
		return chainItem[T]{}, false
	}
	item := c.queue[0]
	c.queue[0] = chainItem[T]{}
	c.queue = c.queue[1:]
	return item, true
}

// step advances the engine by one source read, or one change of source.
func (c *Chain[T]) step(ctx context.Context) error {
	e := &c.e
	if e.cur == nil {
		item, ok, err := c.takeNext()
		if err != nil {
			return err
		}
		if !ok {
			e.final = true
			return nil
		}
		c.start(item)
		return nil
	}
	seg := e.cur
	if !seg.eof {
		return c.readSegment(ctx, seg)
	}
	item, ok, err := c.takeNext()
	if err != nil {
		return err
	}
	switch {
	case !ok:
		e.finish(seg)
	case !c.fixed && !item.format.Equal(c.e.format):
		e.change(seg)
		c.changeTo = &item
	default:
		c.register(e.join(item.src, item.format.RateHz, seg))
	}
	return nil
}

// readSegment reads one block of seg and scatters all but the held samples.
func (c *Chain[T]) readSegment(ctx context.Context, seg *chainSegment[T]) error {
	e := &c.e
	if err := ctx.Err(); err != nil {
		return err
	}
	if seg.failed != nil {
		err := seg.failed
		seg.failed = nil
		return err
	}
	n, err := readSource(ctx, seg.src, e.raw)
	if n < 0 || n > chainBlockFrames {
		return fmt.Errorf("%w: invalid chain source frame count %d", ErrFormat, n)
	}
	if canceled := ctx.Err(); canceled != nil {
		// Drop the interrupted read's own EOF or cancellation. Keep an
		// independent failure for the next read.
		err, _ = retainReadFailure(err, canceled, context.Cause(ctx))
		if n == 0 {
			seg.failed = err
			return canceled
		}
		seg.failed, err = err, nil
	}
	for ch, p := range seg.pend {
		at := len(p)
		p = slices.Grow(p, n)[:at+n]
		for i, v := range e.raw[ch][:n] {
			p[at+i] = float64(v) - e.center
		}
		seg.pend[ch] = p
	}
	seg.nRead += int64(n)
	switch {
	case errors.Is(err, io.EOF):
		seg.eof, err = true, nil
	case n > 0:
		seg.zeros = 0
	case err == nil:
		if seg.zeros++; seg.zeros >= 100 {
			return io.ErrNoProgress
		}
	}
	if !seg.eof {
		e.scatter(seg, len(seg.pend[0])-seg.hold, false)
	}
	return err
}
