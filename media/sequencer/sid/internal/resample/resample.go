// Package resample converts the SID chip sample stream, one sample per
// chip clock cycle, to an audio output rate.
//
// The conversion has two stages. A fifth-order CIC decimator (Hogenauer,
// IEEE Trans. ASSP 29(2), 1981) takes the clock rate of about 1 MHz down to
// an intermediate rate of at least eight times the 20 kHz band of interest.
// Its few integer additions per input frame are the only work done at the
// clock rate. A Kaiser-windowed sinc polyphase filter then makes the exact
// rational step to the output rate and equalizes the CIC droop.
//
// For every clock and output rate from 8000 to 192000 Hz the tests hold the
// chain to these figures: the response is flat within 0.01 dB from DC to
// [Passband] (measured 0.0015 dB), and a tone that aliases into that band,
// from either stage, comes out at least 80 dB down (measured 84 dB at the
// band edge, 100 dB or more below 15 kHz).
package resample

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio/dsp"
)

const (
	// MinOutputHz and MaxOutputHz bound the supported output rates.
	MinOutputHz = 8000
	MaxOutputHz = 192000

	// MaxPassbandHz is the highest frequency kept flat. For output rates
	// below 44100 Hz the passband shrinks in proportion, as the resampling
	// helpers of the audio package do.
	MaxPassbandHz = 20000

	// StopbandDB is the attenuation the sinc stage designs for above the
	// output Nyquist frequency.
	StopbandDB = 90

	cicOrder     = 5
	equalizerTap = 2
	block        = 2048
)

// DefaultGain scales a full-scale 16-bit input to a float32 magnitude of 1.
const DefaultGain = 1.0 / 32768

// Config selects the clock, the output rate and the output scale.
type Config struct {
	// ClockHz is the rate of the input, one sample per chip cycle.
	ClockHz int
	// OutputHz is the rate of the result, from MinOutputHz to MaxOutputHz.
	OutputHz int
	// Gain multiplies each input sample. Zero selects DefaultGain, which
	// maps +-32768 to +-1. Chip samples are added as int32 before filtering,
	// so their sum must stay within the int32 range; the filter state is
	// 64-bit and does not limit the level.
	Gain float64
}

// Resampler converts chip-rate samples to the output rate. Use one
// Resampler per audio stream; it is not safe for concurrent use.
type Resampler struct {
	cfg      Config
	cic      *dsp.CICDecimator
	sinc     *dsp.SincResampler
	mix      []int32
	mid      []float32
	passband float64
	delay    float64
}

// Passband returns the highest frequency, in Hz, that the resampler keeps
// flat for an output rate.
func Passband(outputHz int) float64 {
	return math.Min(MaxPassbandHz, float64(outputHz)*200/441)
}

// New designs a resampler for cfg.
func New(cfg Config) (*Resampler, error) {
	if cfg.OutputHz < MinOutputHz || cfg.OutputHz > MaxOutputHz {
		return nil, fmt.Errorf("resample: output rate %d Hz is outside %d to %d Hz", cfg.OutputHz, MinOutputHz, MaxOutputHz)
	}
	if cfg.ClockHz < 4*cfg.OutputHz {
		return nil, fmt.Errorf("resample: clock %d Hz is too low for output rate %d Hz", cfg.ClockHz, cfg.OutputHz)
	}
	if cfg.Gain == 0 {
		cfg.Gain = DefaultGain
	}
	if cfg.Gain < 0 || math.IsNaN(cfg.Gain) || math.IsInf(cfg.Gain, 0) {
		return nil, errors.New("resample: invalid gain")
	}
	fp := Passband(cfg.OutputHz)
	// The intermediate rate is at least eight passbands, which bounds the
	// CIC droop and alias band, and at least two output rates.
	factor := int(float64(cfg.ClockHz) / math.Max(8*fp, 2*float64(cfg.OutputHz)))
	if factor < 2 {
		return nil, fmt.Errorf("resample: clock %d Hz is too low for output rate %d Hz", cfg.ClockHz, cfg.OutputHz)
	}
	mid := float64(cfg.ClockHz) / float64(factor)
	cic, err := dsp.NewCICDecimator(cicOrder, factor, cfg.Gain)
	if err != nil {
		return nil, err
	}
	eq, err := dsp.CICEqualizer(cicOrder, factor, fp/mid, equalizerTap)
	if err != nil {
		return nil, err
	}
	sinc, err := dsp.NewSincResampler(dsp.SincConfig{
		InputHz:       mid,
		Up:            factor * cfg.OutputHz,
		Down:          cfg.ClockHz,
		PassbandHz:    fp,
		StopbandHz:    float64(cfg.OutputHz) / 2,
		AttenuationDB: StopbandDB,
		Equalizer:     eq,
	})
	if err != nil {
		return nil, err
	}
	// The CIC output for a group of factor inputs sits at the group's last
	// input minus the CIC delay; the sinc stage adds its own delay at the
	// intermediate rate.
	clockDelay := cic.Delay() - float64(factor-1) + float64(factor)*sinc.Delay()
	return &Resampler{
		cfg:      cfg,
		cic:      cic,
		sinc:     sinc,
		passband: fp,
		delay:    clockDelay * float64(cfg.OutputHz) / float64(cfg.ClockHz),
	}, nil
}

// OutputHz returns the output sample rate.
func (r *Resampler) OutputHz() int { return r.cfg.OutputHz }

// Passband returns the highest frequency in Hz that is flat to within the
// documented ripple.
func (r *Resampler) Passband() float64 { return r.passband }

// Delay returns the group delay of the whole chain in output frames. The
// delay is the same at every frequency.
func (r *Resampler) Delay() float64 { return r.delay }

// Factor returns the integer decimation factor of the first stage.
func (r *Resampler) Factor() int { return r.cic.Factor() }

// Reset clears all filter state, for example after a seek.
func (r *Resampler) Reset() {
	r.cic.Reset()
	r.sinc.Reset()
}

// Process converts the sum of the chip streams in srcs and appends the output
// frames to dst. All slices of srcs must have the same length. The result
// does not depend on how the input is split across calls.
func (r *Resampler) Process(dst []float32, srcs ...[]int32) []float32 {
	if len(srcs) == 0 {
		return dst
	}
	n := len(srcs[0])
	for _, s := range srcs[1:] {
		if len(s) != n {
			panic("resample: chip streams differ in length")
		}
	}
	for start := 0; start < n; start += block {
		end := min(start+block, n)
		var in []int32
		if len(srcs) == 1 {
			in = srcs[0][start:end]
		} else {
			if cap(r.mix) < block {
				r.mix = make([]int32, block)
			}
			in = r.mix[:end-start]
			copy(in, srcs[0][start:end])
			for _, s := range srcs[1:] {
				for i, x := range s[start:end] {
					in[i] += x
				}
			}
		}
		r.mid = r.cic.Process(r.mid[:0], in)
		dst = r.sinc.Append(dst, r.mid)
	}
	return dst
}
