package scan

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

// Write is one SID register write of a slice.
type Write struct {
	// Cycle is the CPU cycle of the write, counted from the start of the slice.
	Cycle uint32
	// Chip is the SID index, 0 for the first chip.
	Chip uint8
	// Reg is the register, 0 to 31.
	Reg byte
	// Val is the value written.
	Val byte
}

// Stepper plays a tune one slice at a time. It owns an independent machine
// that nothing else touches.
type Stepper interface {
	// Step plays the next slice and returns dst with the writes of the slice
	// appended, and the length of the slice in CPU cycles. A slice length of 0
	// ends the scan with an error.
	Step(dst []Write) ([]Write, uint64, error)
}

// Kind says how the scan found the length.
type Kind uint8

// Kinds of result.
const (
	// Unknown means neither silence nor a loop was found.
	Unknown Kind = iota
	// Silence means the tune ends in silence; Length is where it starts.
	Silence
	// Loop means the tune repeats; Length is one period.
	Loop
)

func (k Kind) String() string {
	switch k {
	case Silence:
		return "silence"
	case Loop:
		return "loop"
	}
	return "unknown"
}

// Result is the outcome of a scan.
type Result struct {
	Kind Kind
	// Length is the tune length to play: the start of the silence, or one pass
	// of the loop, without the intro. It is 0 for Unknown.
	Length time.Duration
	// Intro and Period describe a Loop: the part before the first pass and the
	// length of one pass. Length is the period alone.
	Intro, Period time.Duration
	// Scanned is how much tune time the scan covered.
	Scanned time.Duration
	// Err is why the scan stopped early: the context error or a stepper error.
	Err error
}

// Config sets the scan. Zero fields take the defaults in brackets.
type Config struct {
	// ClockHz is the CPU clock of the tune, 985248 for PAL and 1022727 for NTSC (PAL).
	ClockHz uint64
	// Models holds the model of each SID, used to judge its envelopes; its
	// length is the tune's SID count. A write to a SID past the list uses
	// the first model ([sid.Model6581] when the list is empty).
	Models []sid.Model
	// Limit is the most tune time to scan (15 minutes).
	Limit time.Duration
	// SilenceFor is the silence that ends a tune (5 s).
	SilenceFor time.Duration
	// Copies, MinSpan, MinPeriod and MinDistinct are the loop rule (2, 40 s, 2 s, 4).
	Copies      int
	MinSpan     time.Duration
	MinPeriod   time.Duration
	MinDistinct int
}

// Defaults of Config. The scan limit, the silence length and the loop rule
// are our choice (C); no source defines when a tune ends or loops.
const (
	DefaultLimit       = 15 * time.Minute
	DefaultSilenceFor  = 5 * time.Second
	DefaultCopies      = 2
	DefaultMinSpan     = 40 * time.Second
	DefaultMinPeriod   = 2 * time.Second
	DefaultMinDistinct = 4
	defaultClockHz     = 985248
)

func (c *Config) fill() {
	if c.ClockHz == 0 {
		c.ClockHz = defaultClockHz
	}
	if c.Limit <= 0 {
		c.Limit = DefaultLimit
	}
	if c.SilenceFor <= 0 {
		c.SilenceFor = DefaultSilenceFor
	}
	if c.Copies < 2 {
		c.Copies = DefaultCopies
	}
	if c.MinSpan <= 0 {
		c.MinSpan = DefaultMinSpan
	}
	if c.MinPeriod <= 0 {
		c.MinPeriod = DefaultMinPeriod
	}
	if c.MinDistinct <= 0 {
		c.MinDistinct = DefaultMinDistinct
	}
}

func (c *Config) cycles(d time.Duration) uint64 {
	return uint64(d) * c.ClockHz / uint64(time.Second)
}

func (c *Config) duration(cycles uint64) time.Duration {
	return time.Duration(cycles * uint64(time.Second) / c.ClockHz)
}

// Handle is a running scan.
type Handle struct {
	done     chan struct{}
	cancel   context.CancelFunc
	progress atomic.Uint64
	clock    uint64
	res      Result
}

// Start scans the tune in a new goroutine and returns at once. The scan ends
// when it has a result, when ctx ends or after Cancel.
func Start(ctx context.Context, st Stepper, cfg Config) *Handle {
	cfg.fill()
	ctx, cancel := context.WithCancel(ctx)
	h := &Handle{done: make(chan struct{}), cancel: cancel, clock: cfg.ClockHz}
	go func() {
		defer close(h.done)
		defer cancel()
		h.res = scan(ctx, st, cfg, &h.progress)
	}()
	return h
}

// Done is closed when the result is ready.
func (h *Handle) Done() <-chan struct{} { return h.done }

// Result returns the result. It blocks until Done is closed.
func (h *Handle) Result() Result {
	<-h.done
	return h.res
}

// Progress returns the tune time scanned so far.
func (h *Handle) Progress() time.Duration {
	return time.Duration(h.progress.Load() * uint64(time.Second) / h.clock)
}

// Cancel stops the scan. Result then reports the context error.
func (h *Handle) Cancel() { h.cancel() }

// Scan runs a scan in the calling goroutine.
func Scan(ctx context.Context, st Stepper, cfg Config) Result {
	cfg.fill()
	return scan(ctx, st, cfg, nil)
}

// ctxEvery is the number of slices between context checks.
const ctxEvery = 64

func scan(ctx context.Context, st Stepper, cfg Config, progress *atomic.Uint64) Result {
	limit := cfg.cycles(cfg.Limit)
	sil := newSilence(cfg)
	var loop *loopDetector
	var buf []Write
	var pos uint64
	fail := func(err error) Result {
		return Result{Scanned: cfg.duration(pos), Err: err}
	}
	for n := 0; pos < limit; n++ {
		if n%ctxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
		}
		var cycles uint64
		var err error
		buf, cycles, err = st.Step(buf[:0])
		if err != nil {
			return fail(err)
		}
		if cycles == 0 {
			return fail(errZeroSlice)
		}
		if loop == nil {
			loop = newLoopDetector(cfg, cycles)
		}
		if start, ok := sil.slice(buf, pos, cycles); ok {
			return Result{Kind: Silence, Length: cfg.duration(start), Scanned: cfg.duration(pos + cycles)}
		}
		if s, p, ok := loop.add(hashWrites(buf), pos, cycles); ok {
			intro, period := cfg.duration(s), cfg.duration(p)
			return Result{Kind: Loop, Length: period, Intro: intro, Period: period, Scanned: cfg.duration(pos + cycles)}
		}
		pos += cycles
		if progress != nil {
			progress.Store(pos)
		}
	}
	return Result{Scanned: cfg.duration(pos)}
}

// hashWrites is FNV-1a over the ordered writes that affect the sound.
func hashWrites(w []Write) uint64 {
	const prime = 1099511628211
	h := uint64(14695981039346656037)
	for _, x := range w {
		if x.Reg >= sid.NumRegs {
			continue
		}
		h = (h ^ uint64(x.Chip)<<16 ^ uint64(x.Reg)<<8 ^ uint64(x.Val)) * prime
	}
	return h
}
