package dsp

import (
	"errors"
	"fmt"
	"math"
)

const (
	defaultSincPhases = 128
	maxSincTaps       = 1 << 14
	sincBlock         = 1024
)

// SincConfig describes a SincResampler. The filter is a Kaiser-windowed sinc
// designed for the rate change; see Kaiser, "Nonrecursive digital filter
// design using the I0-sinh window function", Proc. IEEE ISCAS 1974, and
// Oppenheim and Schafer, Discrete-Time Signal Processing, section 7.5.3.
type SincConfig struct {
	// InputHz is the sample rate of the input. It only scales the design
	// frequencies and need not be an integer.
	InputHz float64
	// Up and Down give the exact ratio: Up output frames per Down input
	// frames. Up cannot exceed Down.
	Up, Down int
	// PassbandHz is the highest frequency that must pass flat. StopbandHz is
	// the lowest frequency that must be attenuated by AttenuationDB.
	PassbandHz, StopbandHz float64
	AttenuationDB          float64
	// Equalizer optionally holds the center tap and one side of a symmetric
	// FIR at the input rate that is folded into the kernel, for example from
	// CICEqualizer.
	Equalizer []float64
	// Phases is the number of kernel phases kept in the table. Between
	// phases the output interpolates linearly. Zero selects 128. A ratio
	// with Up of at most Phases uses exact phases.
	Phases int
}

// SincResampler converts the rate of a mono float32 stream by an exact
// rational ratio with a polyphase windowed-sinc FIR. It keeps filter history
// and phase across calls and delays the signal by Delay input frames.
type SincResampler struct {
	taps     int
	rows     int
	exact    bool
	table    []float32
	delay    float64
	up       int
	step     int
	stepRem  int
	phase    int
	phaseMul float64

	buf    []float32
	filled int
	next   int
}

// NewSincResampler designs the kernel table for cfg.
func NewSincResampler(cfg SincConfig) (*SincResampler, error) {
	if cfg.InputHz <= 0 || cfg.Up <= 0 || cfg.Down < cfg.Up {
		return nil, fmt.Errorf("dsp: invalid sinc resampling ratio %d/%d at %g Hz", cfg.Up, cfg.Down, cfg.InputHz)
	}
	if cfg.PassbandHz <= 0 || cfg.StopbandHz <= cfg.PassbandHz || cfg.StopbandHz > cfg.InputHz/2 {
		return nil, fmt.Errorf("dsp: invalid sinc band edges %g Hz and %g Hz", cfg.PassbandHz, cfg.StopbandHz)
	}
	if cfg.AttenuationDB < 21 || cfg.AttenuationDB > 160 {
		return nil, fmt.Errorf("dsp: sinc attenuation %g dB is outside 21 to 160", cfg.AttenuationDB)
	}
	phases := cfg.Phases
	if phases == 0 {
		phases = defaultSincPhases
	}
	if phases < 2 {
		return nil, errors.New("dsp: sinc resampler needs at least 2 phases")
	}
	g := gcd(cfg.Up, cfg.Down)
	up, down := cfg.Up/g, cfg.Down/g

	// Kaiser's estimate of the order for a given transition width.
	width := (cfg.StopbandHz - cfg.PassbandHz) / cfg.InputHz
	estimate := math.Ceil((cfg.AttenuationDB - 7.95) / (14.36 * width))
	if estimate > maxSincTaps {
		return nil, fmt.Errorf("dsp: sinc transition of %g Hz is too narrow", cfg.StopbandHz-cfg.PassbandHz)
	}
	half := max(2, (int(estimate)+1)/2) // kernel support is half input frames each side
	beta := kaiserBeta(cfg.AttenuationDB)
	cutoff := (cfg.PassbandHz + cfg.StopbandHz) / (2 * cfg.InputHz)

	eq := cfg.Equalizer
	if len(eq) == 0 {
		eq = []float64{1}
	}
	side := len(eq) - 1
	taps := 2 * (half + side)
	// Round up so each row is a multiple of four floats for vector kernels.
	paddedTaps := (taps + 3) &^ 3

	r := &SincResampler{
		taps:    paddedTaps,
		up:      up,
		step:    down / up,
		stepRem: down % up,
		delay:   float64(half + side),
	}
	r.exact = up <= phases
	r.rows = phases + 1
	if r.exact {
		r.rows = up
		r.phaseMul = 1
	} else {
		r.phaseMul = float64(phases) / float64(up)
	}
	r.table = make([]float32, r.rows*2*paddedTaps)
	row := make([]float64, taps)
	for p := range r.rows {
		var frac float64
		if r.exact {
			frac = float64(p) / float64(up)
		} else {
			frac = float64(p) / float64(phases)
		}
		var sum float64
		for j := range row {
			// Offset of input tap j from the output time, in input frames.
			t := float64(half+side-1-j) + frac
			var w float64
			for i, c := range eq {
				if i == 0 {
					w += c * kaiserSinc(t, cutoff, half, beta)
					continue
				}
				w += c * (kaiserSinc(t-float64(i), cutoff, half, beta) + kaiserSinc(t+float64(i), cutoff, half, beta))
			}
			row[j] = w
			sum += w
		}
		// Pad on the old side so the newest tap stays at the window end.
		out := r.table[p*2*paddedTaps+paddedTaps-taps : p*2*paddedTaps+paddedTaps]
		for j, w := range row {
			out[j] = float32(w / sum)
		}
	}
	if !r.exact {
		// Store each row's difference to the next so an output is a pair of
		// dot products: a + frac*d.
		for p := range r.rows - 1 {
			a := r.table[p*2*paddedTaps : p*2*paddedTaps+paddedTaps]
			n := r.table[(p+1)*2*paddedTaps : (p+1)*2*paddedTaps+paddedTaps]
			d := r.table[p*2*paddedTaps+paddedTaps : (p+1)*2*paddedTaps]
			for j := range d {
				d[j] = n[j] - a[j]
			}
		}
	}
	r.buf = make([]float32, paddedTaps+sincBlock)
	r.Reset()
	return r, nil
}

// kaiserBeta returns the Kaiser window shape for a stopband attenuation in dB.
func kaiserBeta(atten float64) float64 {
	switch {
	case atten > 50:
		return 0.1102 * (atten - 8.7)
	case atten >= 21:
		return 0.5842*math.Pow(atten-21, 0.4) + 0.07886*(atten-21)
	}
	return 0
}

func besselI0(x float64) float64 {
	sum, term := 1.0, 1.0
	q := x * x / 4
	for k := 1; k < 200; k++ {
		term *= q / float64(k*k)
		sum += term
		if term < sum*1e-17 {
			break
		}
	}
	return sum
}

// kaiserSinc is the lowpass impulse response 2*fc*sinc(2*fc*t) times a
// Kaiser window of half-width half, with fc as a fraction of the input rate.
func kaiserSinc(t, cutoff float64, half int, beta float64) float64 {
	r := t / float64(half)
	if r <= -1 || r >= 1 {
		return 0
	}
	window := besselI0(beta*math.Sqrt(1-r*r)) / besselI0(beta)
	if t == 0 {
		return 2 * cutoff * window
	}
	x := 2 * math.Pi * cutoff * t
	return math.Sin(x) / (math.Pi * t) * window
}

// Taps returns the number of filter taps per output frame.
func (r *SincResampler) Taps() int { return r.taps }

// Delay returns the group delay in input frames.
func (r *SincResampler) Delay() float64 { return r.delay }

// Reset clears the filter history, as if the stream started with silence.
func (r *SincResampler) Reset() {
	clear(r.buf)
	r.filled = r.taps - 1
	r.next = r.taps - 1
	r.phase = 0
}

// Append resamples src and appends the output frames to dst. It consumes all
// of src and keeps state across calls, so the result does not depend on how
// the input is split. The first output frame needs only the first input
// frame, with earlier history taken as silence.
func (r *SincResampler) Append(dst, src []float32) []float32 {
	for len(src) > 0 {
		n := copy(r.buf[r.filled:], src)
		src = src[n:]
		r.filled += n
		dst = r.run(dst)
		// Drop history the next window no longer covers.
		shift := min(max(r.next-(r.taps-1), 0), r.filled)
		if shift > 0 {
			copy(r.buf, r.buf[shift:r.filled])
			r.filled -= shift
			r.next -= shift
		}
	}
	return dst
}

func (r *SincResampler) run(dst []float32) []float32 {
	stride := 2 * r.taps
	for r.next < r.filled {
		window := r.buf[r.next-(r.taps-1) : r.next+1]
		var value float32
		if r.exact {
			a := r.table[r.phase*stride : r.phase*stride+r.taps]
			value = dotF32(window, a)
		} else {
			x := float64(r.phase) * r.phaseMul
			row := int(x)
			frac := float32(x - float64(row))
			a := r.table[row*stride : row*stride+r.taps]
			d := r.table[row*stride+r.taps : (row+1)*stride]
			sa, sd := dot2F32(window, a, d)
			value = sa + frac*sd
		}
		dst = append(dst, value)
		r.next += r.step
		r.phase += r.stepRem
		if r.phase >= r.up {
			r.phase -= r.up
			r.next++
		}
	}
	return dst
}
