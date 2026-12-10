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

type replayOptions struct {
	Paula      bool
	engineSet  bool
	Dialect    Dialect
	dialectSet bool
	Timing     Timing
}

// Option adjusts how [NewReplay] builds a replay. Without options a PC
// signature uses the software engine, an Amiga signature uses Paula, the
// dialect is the one the header signature selects (NoiseTracker for "N.T.",
// otherwise ProTracker, including for ambiguous M.K. files), and the timing
// follows the dialect. The media reader registers the module with these same
// defaults.
type Option func(*replayOptions)

// WithPaula selects the Paula engine, with word DMA and band-limited sample
// stepping. It is the default for Amiga signatures. PC signatures require the
// software engine, so Paula rejects them. When both [WithPaula] and
// [WithSoftware] are given, the last one wins.
func WithPaula() Option {
	return func(o *replayOptions) { o.Paula, o.engineSet = true, true }
}

// WithSoftware selects the software engine with linear sample interpolation
// instead of Paula for an Amiga signature. PC signatures always use it. When
// both [WithPaula] and [WithSoftware] are given, the last one wins.
func WithSoftware() Option {
	return func(o *replayOptions) { o.Paula, o.engineSet = false, true }
}

// WithDialect chooses the effect and song flow rules, overriding the dialect
// the header signature selects. Without it the dialect is [NoiseTracker] for
// an "N.T." signature and [ProTracker] otherwise.
func WithDialect(dialect Dialect) Option {
	return func(o *replayOptions) { o.Dialect, o.dialectSet = dialect, true }
}

// WithTiming chooses the interrupt and Paula clock. The default is
// [DefaultTiming]: PAL CIA for ProTracker, PAL VBlank for NoiseTracker.
func WithTiming(timing Timing) Option {
	return func(o *replayOptions) { o.Timing = timing }
}

func (o replayOptions) timing() (Timing, error) {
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
