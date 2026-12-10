package scan

import (
	"errors"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

var errZeroSlice = errors.New("scan: stepper returned an empty slice")

const (
	regFilterLo = 0x15
	regModeVol  = 0x18
)

// silence replays the writes into a digital SID core per chip and tracks how
// long everything has been quiet.
type silence struct {
	chips    []*sid.Chip
	vol      []byte
	models   []sid.Model
	need     uint64 // cycles of silence that end the tune
	heard    bool   // some slice has been audible
	since    uint64 // start of the current silence
	inSilent bool
	volZero  []bool // per chip, scratch for slice
}

func newSilence(cfg Config) *silence {
	n := max(len(cfg.Models), 1)
	return &silence{
		chips:  make([]*sid.Chip, n),
		vol:    make([]byte, n),
		models: cfg.Models,
		need:   cfg.cycles(cfg.SilenceFor),
	}
}

// chip returns chip i, growing the set for an index past the SID count.
func (s *silence) chip(i int) *sid.Chip {
	for i >= len(s.chips) {
		s.chips = append(s.chips, nil)
		s.vol = append(s.vol, 0)
	}
	if s.chips[i] == nil {
		m := sid.Model6581
		switch {
		case i < len(s.models):
			m = s.models[i]
		case len(s.models) > 0:
			m = s.models[0]
		}
		s.chips[i] = sid.New(m)
	}
	return s.chips[i]
}

// slice feeds one slice starting at cycle pos. It returns the start of the
// silence when the silence has lasted long enough.
func (s *silence) slice(w []Write, pos, cycles uint64) (uint64, bool) {
	for _, x := range w {
		if x.Reg < sid.NumRegs {
			s.chip(int(x.Chip))
		}
	}
	volZero := s.volZero[:0]
	for _, v := range s.vol {
		volZero = append(volZero, v == 0)
	}
	s.volZero = volZero
	for _, x := range w {
		c := int(x.Chip)
		if x.Reg >= sid.NumRegs {
			continue
		}
		// Only the gate and the ADSR registers shape an envelope. The
		// oscillators stay at frequency 0 and no waveform, so the core can
		// skip over long stretches instead of clocking every cycle.
		switch r := x.Reg; {
		case r < regFilterLo && r%7 == 4:
			s.chip(c).Write(r, x.Val&1, pos+uint64(x.Cycle))
		case r < regFilterLo && r%7 >= 5:
			s.chip(c).Write(r, x.Val, pos+uint64(x.Cycle))
		}
		if x.Reg == regModeVol {
			s.vol[c] = x.Val & 15
			volZero[c] = volZero[c] && s.vol[c] == 0
		}
	}
	quiet := true
	for i, c := range s.chips {
		if c == nil {
			continue
		}
		c.ClockTo(pos + cycles)
		if !volZero[i] && c.Envelope(0)|c.Envelope(1)|c.Envelope(2) != 0 {
			quiet = false
		}
	}
	if !quiet {
		s.heard, s.inSilent = true, false
		return 0, false
	}
	if !s.heard {
		return 0, false
	}
	if !s.inSilent {
		s.inSilent, s.since = true, pos
	}
	if pos+cycles-s.since >= s.need {
		return s.since, true
	}
	return 0, false
}
