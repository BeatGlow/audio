package mod

import "fmt"

// Dialect chooses the effect and song flow rules used for a four-channel MOD.
type Dialect uint8

const (
	ProTracker   Dialect = iota // ProTracker 2.
	NoiseTracker                // NoiseTracker 2.
)

// Timing chooses the replay interrupt and Paula clock.
type Timing uint8

const (
	DefaultTiming Timing = iota // PAL CIA for ProTracker, PAL VBlank for NoiseTracker.
	PALCIA                      // PAL CIA tempo timer and PAL Paula clock.
	PALVBlank                   // PAL 313-line display interrupt and PAL Paula clock.
	NTSCVBlank                  // Nominal 60 Hz display interrupt and NTSC Paula clock.
)

// ReplayOptions selects the profile for a four-channel module. The zero value
// uses the ProTracker 2 PAL CIA profile, including for ambiguous M.K. files.
type ReplayOptions struct {
	Dialect Dialect
	Timing  Timing
}

func (o ReplayOptions) timing() (Timing, error) {
	if o.Dialect != ProTracker && o.Dialect != NoiseTracker {
		return 0, fmt.Errorf("MOD: unknown dialect %d", o.Dialect)
	}
	timing := o.Timing
	if timing == DefaultTiming {
		timing = PALCIA
		if o.Dialect == NoiseTracker {
			timing = PALVBlank
		}
	}
	switch timing {
	case PALCIA:
		if o.Dialect == NoiseTracker {
			return 0, fmt.Errorf("MOD: NoiseTracker requires VBlank timing")
		}
	case PALVBlank, NTSCVBlank:
	default:
		return 0, fmt.Errorf("MOD: unknown timing mode %d", timing)
	}
	return timing, nil
}

func (t Timing) initialTickSeconds() float64 {
	switch t {
	case PALVBlank:
		// ProTracker 2's non-interlaced PAL field has 313 lines of 227 CCKs.
		return 313 * 227 / paulaClock
	case NTSCVBlank:
		return 1.0 / 60
	default:
		return tickSeconds(125)
	}
}

func (t Timing) paulaClock() float64 {
	if t == NTSCVBlank {
		return 3579545.0
	}
	return paulaClock
}
