package sid

import (
	"fmt"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
	chip "github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

const (
	// chunkCycles is how far the machine runs between renders (C).
	chunkCycles = 20000

	// ioBlock is the longest run of chip cycles rendered at once (C).
	ioBlock = 4096

	// initLimit is how long the init routine may run before the driver
	// takes it for the main program of the tune: five seconds (C). The
	// reason: the longest PSID init in HVSC that returns runs 3.3 s (Julian
	// Jaymz, Square_Two), and play must not start before it is done.
	initLimit = 5 * c64.ClockPAL
)

// player runs a tune on a machine and renders its chips.
//
// The chips are lazy: a SID access at a CPU cycle first renders every chip
// up to that cycle, so each write lands on its sample. The rendered chip
// samples go through the resampler into out. A seek fast-forwards with the
// chip output dropped before the resampler and mixed by a mixer that does
// nothing, which leaves the cheap waveform generation.
type player struct {
	mod   *Module
	m     *c64.Machine
	chips []*chip.Chip
	rs    *renderer
	clock uint64
	rate  int

	origin  uint64 // Cycle tune time starts at: the end of the ROM reset.
	now     uint64 // Cycle every chip is rendered to.
	skipEnd uint64 // Chip output before this cycle is dropped, not resampled.
	mixers  []chip.Mixer
	lazy    bool // The chips catch up only when accessed, and render nothing.
	ffMode  int  // Fast-forward strategy, for tests; ffAuto normally.

	onWrite func() // Called on every SID register write when set; for tests.

	fm *fmDevice // The FM Sound Expander, or nil.

	bufs [][]int32
	srcs [][]int32
	out  []float32 // Left output, or the mono mix; out[head:] is not yet read.
	outR []float32 // Right output; empty for a mono mix.
	head int
}

// tap is the bus view of one chip.
type tap struct {
	p *player
	i int
}

func (t tap) Read(reg byte, cycle uint64) byte {
	t.p.sync(cycle)
	return t.p.chips[t.i].Read(reg, cycle)
}

func (t tap) Write(reg, v byte, cycle uint64) {
	t.p.sync(cycle)
	if t.p.onWrite != nil {
		t.p.onWrite()
	}
	t.p.chips[t.i].Write(reg, v, cycle)
}

// newPlayer builds the machine for a tune and runs its init routine. A
// resampler left over from an earlier player of the same tune and rate may
// be passed as rs; designing one costs more than a restart should.
func newPlayer(mod *Module, rate int, rs *renderer) (*player, error) {
	f := mod.file
	std := mod.standard()
	clock := std.Clock()
	rs, err := newRenderer(int(clock), rate, panPositions(f), mod.stereo, rs)
	if err != nil {
		return nil, err
	}
	base, ok := c64.DriverBase(f)
	if !ok {
		return nil, fmt.Errorf("sid: no free RAM for the driver beside the tune at $%04X", f.LoadAddress)
	}
	p := &player{mod: mod, rs: rs, clock: clock, rate: rate}
	rom := c64.ROMFor(f)
	if mod.rom != nil {
		rom = *mod.rom
	}
	cfg := c64.Config{Standard: std, Stub: base, ROM: rom, Images: mod.roms}
	if rom == c64.ROMOriginal && mod.roms == nil {
		return nil, ErrNoROMs
	}
	for i, model := range mod.models() {
		c := chip.New(model)
		mx := chip.NewAnalogMixer(model)
		mx.SetClock(float64(clock))
		c.SetMixer(mx)
		p.chips = append(p.chips, c)
		p.mixers = append(p.mixers, mx)
		p.bufs = append(p.bufs, make([]int32, ioBlock))
		if i == 0 {
			cfg.SID = tap{p, 0}
		} else {
			cfg.Extra = append(cfg.Extra, c64.SIDMap{Addr: f.SIDAddrs[i-1], SID: tap{p, i}})
		}
	}
	if f.FMOPL {
		if p.fm, err = newFMDevice(p); err != nil {
			return nil, fmt.Errorf("sid: FM: %w", err)
		}
		cfg.IO2 = p.fm
	}
	p.srcs = make([][]int32, len(p.chips))
	p.lazy = true // The ROM reset writes the SID; its time is not tune time.
	p.m = c64.New(cfg)
	p.lazy = false
	if cfg.ROM == c64.ROMOriginal {
		p.begin()
	}
	if err := c64.StartTune(p.m, f, mod.song, initLimit); err != nil {
		return nil, fmt.Errorf("sid: %w", err)
	}
	return p, nil
}

// begin starts tune time at the cycle the machine has reached: the chips run
// idle up to it and the first output sample is that cycle.
func (p *player) begin() {
	p.origin = p.m.CPU().Cycles
	for _, c := range p.chips {
		c.ClockTo(p.origin)
	}
	p.now = p.origin
}

// sync renders every chip up to a CPU cycle.
func (p *player) sync(to uint64) {
	if p.lazy {
		return
	}
	for p.now < to {
		n := min(to-p.now, ioBlock)
		skipping := p.now < p.skipEnd
		if skipping {
			n = min(n, p.skipEnd-p.now)
		}
		for i, c := range p.chips {
			p.srcs[i] = p.bufs[i][:n]
			c.Output(p.srcs[i])
		}
		p.now += n
		if skipping {
			if p.now == p.skipEnd {
				p.endSkip()
			}
			continue
		}
		n0 := len(p.out)
		p.out, p.outR = p.rs.process(p.out, p.outR, p.srcs)
		if p.fm != nil {
			var r []float32
			if p.rs.stereo() {
				r = p.outR[n0:]
			}
			p.fm.mix(p.out[n0:], r)
		}
	}
}

// advance runs the machine one chunk and renders it.
func (p *player) advance() {
	c := p.m.CPU()
	if c.Jammed {
		// A jammed CPU writes nothing more; the chips keep running.
		p.sync(p.now + chunkCycles)
		return
	}
	p.m.Run(c.Cycles + chunkCycles)
	p.sync(c.Cycles)
}

// avail returns the rendered frames not yet taken.
func (p *player) avail() int { return len(p.out) - p.head }

// take drops n frames from the front of the output and returns them, for
// the left and the right channel. A mono mix returns the same slice twice.
func (p *player) take(n int) (l, r []float32) {
	l = p.out[p.head : p.head+n]
	r = l
	if p.rs.stereo() {
		r = p.outR[p.head : p.head+n]
	}
	p.head += n
	return l, r
}

// compact moves the unread output to the front of the buffer.
func (p *player) compact() {
	if p.head == len(p.out) {
		p.out, p.outR, p.head = p.out[:0], p.outR[:0], 0
	} else if p.head >= 1<<15 {
		p.out = p.out[:copy(p.out, p.out[p.head:])]
		if p.rs.stereo() {
			p.outR = p.outR[:copy(p.outR, p.outR[p.head:])]
		}
		p.head = 0
	}
}

// nullMixer produces nothing. The chips still generate their waveforms and
// envelopes, so their state stays exact.
type nullMixer struct{}

func (nullMixer) MixBlock(*chip.Block, []int32) {}

// endSkip ends a fast-forward: the resampler starts afresh on this cycle and
// the chips mix again.
func (p *player) endSkip() {
	if p.fm != nil && p.skipEnd > p.origin {
		p.fm.skipTo(int64((p.skipEnd - p.origin) * uint64(p.rate) / p.clock))
	}
	p.rs.reset()
	for i, c := range p.chips {
		c.SetMixer(p.mixers[i])
	}
}

// Fast-forward strategies. A lazy run leaves the chips to catch up when the
// tune touches them, which is cheapest for tunes with few chip events per
// frame. A bulk run renders the chips' waveforms in blocks with a mixer that
// does nothing, which is cheapest when the tune keeps the chips busy.
// ffAuto times a second of each and takes the faster for the rest (C: the
// probe length; both strategies give the same state, only the speed differs).
const (
	ffAuto = iota
	ffLazy
	ffBulk
)

// lazyRun runs the tune with the chips lazy until the machine is about to
// reach cycle limit, then brings every chip to one cycle.
func (p *player) lazyRun(limit uint64, cancel func() error) error {
	c := p.m.CPU()
	p.lazy = true
	defer func() {
		p.lazy = false
		at := p.now
		for _, ch := range p.chips {
			at = max(at, ch.Cycle())
		}
		for _, ch := range p.chips {
			ch.ClockTo(at)
		}
		p.now = at
	}()
	for !c.Jammed && c.Cycles+16 < limit {
		if err := cancel(); err != nil {
			return err
		}
		p.m.Run(min(limit-16, c.Cycles+1<<20))
	}
	return nil
}

// bulkRun runs the tune with the chips rendered through the null mixer until
// the chips reach cycle limit.
func (p *player) bulkRun(limit uint64, cancel func() error) error {
	for p.now < limit {
		if err := cancel(); err != nil {
			return err
		}
		p.advance()
	}
	return nil
}

// fastForward runs the tune up to cycle target without producing audio,
// then carries on rendering from there. The output restarts at exactly
// target: the resampler is reset on that cycle, so the samples that follow
// are the ones a play-through would give, up to the analog stage state, which
// the caller settles by rendering and dropping a run of output.
// It stops early when cancel returns an error.
func (p *player) fastForward(target uint64, cancel func() error) error {
	p.out, p.outR, p.head = p.out[:0], p.outR[:0], 0
	p.skipEnd = max(target, p.now)
	if p.now == p.skipEnd {
		p.endSkip()
		return nil
	}
	for _, c := range p.chips {
		c.SetMixer(nullMixer{})
	}
	err := p.skip(cancel)
	if err != nil {
		p.skipEnd = p.now
		p.endSkip()
	}
	return err
}

// skip runs to skipEnd with the chosen strategy and ends in a bulk run, so
// that the resampler starts on skipEnd with every chip rendered to it.
func (p *player) skip(cancel func() error) error {
	c := p.m.CPU()
	target := p.skipEnd
	mode := p.ffMode
	if mode == ffAuto {
		probe := p.clock
		if target < c.Cycles+3*probe {
			mode = ffBulk
		} else {
			start, from := time.Now(), c.Cycles
			if err := p.lazyRun(c.Cycles+probe, cancel); err != nil {
				return err
			}
			lazy := time.Since(start) * time.Duration(probe) / time.Duration(max(c.Cycles-from, 1))
			start, from = time.Now(), c.Cycles
			if err := p.bulkRun(p.now+probe, cancel); err != nil {
				return err
			}
			bulk := time.Since(start) * time.Duration(probe) / time.Duration(max(c.Cycles-from, 1))
			mode = ffBulk
			if lazy < bulk {
				mode = ffLazy
			}
		}
	}
	if mode == ffLazy {
		if err := p.lazyRun(target, cancel); err != nil {
			return err
		}
	}
	return p.bulkRun(target, cancel)
}
