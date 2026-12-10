package scan

import (
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
)

// errNoROMs reports an RSID tune without ROM images.
var errNoROMs = errors.New("scan: RSID tune without the C64 ROMs")

const (
	// initLimit is how long init may run, as in the player: five seconds
	// (C, see initLimit in the sid package).
	initLimit = 5 * c64.ClockPAL
	// probeLimit is the tune time the probe machine measures the cadence over
	// (20 s), and probeEvents the number of events it gathers (C: both are
	// our choice, no source gives them).
	probeLimit  = 20 * c64.ClockPAL
	probeEvents = 400
	// minEvents is the fewest events that make a cadence (C).
	minEvents = 12
	// maxPattern is the longest pattern of unequal gaps taken for one period,
	// such as two raster interrupts per frame (C).
	maxPattern = 4
	// gapTolerance is the jitter in cycles that two gaps may differ by and still
	// count as equal: the interrupt waits for the running instruction and for
	// VIC bad lines (C: the value is our choice).
	gapTolerance = 64
)

// TuneStepper plays a PSID or RSID tune on its own c64.Machine and steps it
// one play period at a time.
type TuneStepper struct {
	m      *c64.Machine
	rec    []*chipRec
	base   uint64 // Cycle of the current slice start.
	period uint64
	cadent bool
}

// chipRec records the writes of one SID.
type chipRec struct {
	chip   uint8
	writes []recWrite
}

type recWrite struct {
	cycle    uint64
	chip     uint8
	reg, val byte
}

func (r *chipRec) Read(byte, uint64) byte { return 0 }

func (r *chipRec) Write(reg, v byte, cycle uint64) {
	r.writes = append(r.writes, recWrite{cycle, r.chip, reg, v})
}

// NewTuneStepper loads subtune song (counted from 1) of f and measures its
// cadence on a throwaway machine, so that slices start at the same phase of the
// play routine and hold the same calls. The cadence rule is our choice (C):
//
//   - the play routine calls, for a PSID tune with a play address;
//   - the period of the interrupt entries (IRQ and NMI) the tune causes, for an
//     RSID tune and for a PSID tune that sets up its own interrupt, taking the
//     shortest pattern of gaps that repeats (a tune with two raster interrupts
//     per frame has a period of one frame);
//   - one video frame, when no cadence shows within 20 s of tune time.
//
// An RSID tune runs on the original ROMs, which roms holds; it may be nil
// for a PSID tune.
func NewTuneStepper(f *psid.File, song int, roms *c64.ROMImages) (*TuneStepper, error) {
	m, rec, err := newTuneMachine(f, song, roms)
	if err != nil {
		return nil, err
	}
	probe, _, err := newTuneMachine(f, song, roms)
	if err != nil {
		return nil, err
	}
	s := &TuneStepper{m: m, rec: rec}
	if f.PlayAddress != 0 && !f.RSID {
		s.base, s.period, s.cadent = playCadence(probe, f.PlayAddress)
	} else {
		s.base, s.period, s.cadent = interruptCadence(probe)
	}
	if !s.cadent {
		s.base, s.period = m.CPU().Cycles, m.FrameCycles()
	}
	s.base = max(s.base, m.CPU().Cycles)
	m.Run(s.base)
	return s, nil
}

// Cadent reports whether the slices follow the play cadence of the tune, not
// just frames.
func (s *TuneStepper) Cadent() bool { return s.cadent }

func newTuneMachine(f *psid.File, song int, roms *c64.ROMImages) (*c64.Machine, []*chipRec, error) {
	base, ok := c64.DriverBase(f)
	if !ok {
		return nil, nil, fmt.Errorf("no free RAM for the driver beside the tune at $%04X", f.LoadAddress)
	}
	std := c64.TuneStandard(f)
	recs := []*chipRec{{chip: 0}}
	cfg := c64.Config{Standard: std, Stub: base, SID: recs[0], ROM: c64.ROMFor(f), Images: roms}
	if cfg.ROM == c64.ROMOriginal && roms == nil {
		return nil, nil, errNoROMs
	}
	for i, addr := range f.SIDAddrs {
		r := &chipRec{chip: uint8(i + 1)}
		recs = append(recs, r)
		cfg.Extra = append(cfg.Extra, c64.SIDMap{Addr: addr, SID: r})
	}
	m := c64.New(cfg)
	if err := c64.StartTune(m, f, song, initLimit); err != nil {
		return nil, nil, err
	}
	return m, recs, nil
}

// playCadence times the calls of the play routine with single steps.
func playCadence(m *c64.Machine, play uint16) (base, period uint64, ok bool) {
	c := m.CPU()
	var calls []uint64
	start := c.Cycles
	for c.Cycles < start+probeLimit && len(calls) < probeEvents && !c.Jammed {
		if c.PC == play {
			calls = append(calls, c.Cycles)
		}
		c.Step()
	}
	if len(calls) < minEvents {
		return 0, 0, false
	}
	diffs := make([]uint64, len(calls)-1)
	for i := range diffs {
		diffs[i] = calls[i+1] - calls[i]
	}
	slices.Sort(diffs)
	return calls[0], diffs[len(diffs)/2], true
}

// interruptCadence times the interrupt entries. An entry is a single step that
// pushes three bytes and was not a BRK.
func interruptCadence(m *c64.Machine) (base, period uint64, ok bool) {
	c := m.CPU()
	type entry struct{ cycle, pc uint64 }
	var all []entry
	start := c.Cycles
	for c.Cycles < start+probeLimit && len(all) < probeEvents && !c.Jammed {
		cy, s, op := c.Cycles, c.S, c.RAM[c.PC]
		c.Step()
		if c.S == s-3 && op != 0x00 && c.P&mos6510.FlagI != 0 {
			all = append(all, entry{cy, uint64(c.PC)})
		}
	}
	times := func(keep func(entry) bool) []uint64 {
		var t []uint64
		for _, e := range all {
			if keep(e) {
				t = append(t, e.cycle)
			}
		}
		return t
	}
	if base, period, ok = periodOf(times(func(entry) bool { return true })); ok {
		return
	}
	// Mixed sources, such as the system timer beside the tune's raster
	// interrupt: try each handler entry alone.
	count := map[uint64]int{}
	for _, e := range all {
		count[e.pc]++
	}
	pcs := make([]uint64, 0, len(count))
	for pc := range count {
		pcs = append(pcs, pc)
	}
	slices.SortFunc(pcs, func(a, b uint64) int { return count[b] - count[a] })
	for _, pc := range pcs {
		if base, period, ok = periodOf(times(func(e entry) bool { return e.pc == pc })); ok {
			return
		}
	}
	return 0, 0, false
}

// periodOf finds the shortest pattern of at most maxPattern gaps that repeats
// through the event times. It returns the period, the sum of the gaps of the
// pattern, and the earliest phase of the events inside the period as base.
func periodOf(t []uint64) (base, period uint64, ok bool) {
	if len(t) < minEvents {
		return 0, 0, false
	}
	gaps := make([]uint64, len(t)-1)
	for i := range gaps {
		gaps[i] = t[i+1] - t[i]
	}
	near := func(a, b uint64) bool { return a+gapTolerance >= b && b+gapTolerance >= a }
	for k := 1; k <= maxPattern; k++ {
		n := len(t) - k
		if n < 8*k {
			break
		}
		same := 0
		for i := 0; i+k < len(gaps); i++ {
			if near(gaps[i], gaps[i+k]) {
				same++
			}
		}
		if same*10 < (len(gaps)-k)*9 {
			continue
		}
		sums := make([]uint64, n)
		for i := range sums {
			sums[i] = t[i+k] - t[i]
		}
		slices.Sort(sums)
		period = sums[n/2]
		if period < 1000 {
			continue
		}
		// Phase of every event of the same pattern slot in the first period,
		// signed so that jitter either way keeps the slice boundary before the
		// earliest entry.
		best := int64(0)
		for i := 0; i < len(t); i += k {
			r := int64((t[i] - t[0]) % period)
			if r > int64(period)/2 {
				r -= int64(period)
			}
			best = min(best, r)
		}
		return uint64(int64(t[0]) + best), period, true
	}
	return 0, 0, false
}

// Step plays the next slice. The writes before the first slice, those of init,
// belong to it at cycle 0.
func (s *TuneStepper) Step(dst []Write) ([]Write, uint64, error) {
	end := s.base + s.period
	s.m.Run(end)
	for _, r := range s.rec {
		for _, w := range r.writes {
			dst = append(dst, Write{Cycle: uint32(max(w.cycle, s.base) - s.base), Chip: w.chip, Reg: w.reg, Val: w.val})
		}
		r.writes = r.writes[:0]
	}
	if len(s.rec) > 1 {
		// Keep the order of the writes across chips: stable sort by cycle.
		slices.SortStableFunc(dst, func(a, b Write) int { return int(a.Cycle) - int(b.Cycle) })
	}
	s.base = end
	return dst, s.period, nil
}
