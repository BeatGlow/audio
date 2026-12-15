package dsp

import (
	"fmt"
	"math"
	"math/big"
)

const (
	// kaiserMaxCoefficients bounds the coefficient table of a Kaiser
	// resampler, so that every phase of a ratio is exact when it fits.
	kaiserMaxCoefficients = 1 << 21
	// kaiserMaxPhases bounds the phases of an interpolated table.
	kaiserMaxPhases = 8193
	kaiserMaxTaps   = 1 << 15
	// kaiserFloat64TableBytes is the largest table kept as float64.
	kaiserFloat64TableBytes = 128 << 10
)

// NewKaiserPlanarResampler designs a polyphase resampler with a Kaiser-windowed
// sinc kernel for the lower of the two rates. The response is flat up to
// passbandHz, which must lie below the lower Nyquist frequency, and is
// attenuationDB below unity from the lower Nyquist frequency upwards. Between
// the two lies the transition band, centered on their mean.
//
// The kernel spans (attenuationDB-7.95)/(14.36*transition) seconds, the order
// estimate of Kaiser, "Nonrecursive digital filter design using the I0-sinh
// window function", Proc. IEEE ISCAS 1974, with the window shape parameter of
// the same paper: beta = 0.1102*(attenuationDB-8.7). Oppenheim and Schafer,
// Discrete-Time Signal Processing, section 7.5.3 give both formulas. Crochiere
// and Rabiner, Multirate Digital Signal Processing, chapter 3, describe the
// polyphase structure: output k lies at input time k*inputRateHz/outputRateHz
// and reads one coefficient row selected by its fractional part.
//
// Every phase of the ratio gets an exact row when the table stays within two
// million coefficients. Larger ratios keep up to 8,193 rows spaced evenly in
// the fraction and interpolate linearly between neighbors.
//
// The filter is causal. Output k is the band-limited signal at input time
// k*inputRateHz/outputRateHz minus Delay input frames, with silent history
// before the first input frame. Unlike [NewPlanarResampler], the filter then
// has linear phase and the gain is exactly one at every phase.
func NewKaiserPlanarResampler(inputRateHz, outputRateHz, passbandHz, channels int, attenuationDB float64) (*PlanarResampler, error) {
	if inputRateHz == outputRateHz {
		return nil, fmt.Errorf("invalid resampling geometry: %d Hz to %d Hz, %d channels", inputRateHz, outputRateHz, channels)
	}
	return NewKaiserPlanarResamplerAt(inputRateHz, outputRateHz, passbandHz, channels, attenuationDB, 0, 1)
}

// MaxOffsetDen is the largest denominator of a resampler offset.
const MaxOffsetDen = 1 << 32

// NewKaiserPlanarResamplerAt is [NewKaiserPlanarResampler] with output frame
// k at input time offsetNum/offsetDen + k*inputRateHz/outputRateHz, before
// the delay of the filter. The offset must not be negative and offsetDen
// must lie between 1 and [MaxOffsetDen]. Equal rates are allowed: the
// filter then shifts the signal by the offset at the same rate.
//
// A constant offset moves every output frame by the same fraction of an
// input frame, so the outputs still use only the phases of the ratio. Each
// row of the coefficient table is designed at its phase plus the offset, and
// the table keeps its size. A cascade applies the fraction of the offset in
// its first stage and the whole input frames in its second.
func NewKaiserPlanarResamplerAt(inputRateHz, outputRateHz, passbandHz, channels int, attenuationDB float64, offsetNum, offsetDen int64) (*PlanarResampler, error) {
	if err := checkKaiserGeometry(inputRateHz, outputRateHz, passbandHz, channels, attenuationDB); err != nil {
		return nil, err
	}
	offset, err := newResampleOffset(offsetNum, offsetDen)
	if err != nil {
		return nil, err
	}
	lower, higher := min(inputRateHz, outputRateHz), max(inputRateHz, outputRateHz)
	nyquist := float64(lower) / 2
	if higher/2 < lower || lower > math.MaxInt/2 {
		return newKaiserStage(inputRateHz, outputRateHz, float64(passbandHz), nyquist, channels, attenuationDB, offset)
	}
	return newKaiserCascade(inputRateHz, outputRateHz, passbandHz, channels, attenuationDB, offset)
}

// resampleOffset is the input time of output frame 0: whole frames and the
// fraction num/den, in lowest terms.
type resampleOffset struct {
	whole, num, den uint64
}

func newResampleOffset(num, den int64) (resampleOffset, error) {
	if num < 0 || den <= 0 || den > MaxOffsetDen {
		return resampleOffset{}, fmt.Errorf("resampling offset %d/%d needs a non-negative numerator and a denominator from 1 to %d", num, den, int64(MaxOffsetDen))
	}
	whole, rest := num/den, num%den
	g := gcd64(uint64(rest), uint64(den))
	return resampleOffset{whole: uint64(whole), num: uint64(rest) / g, den: uint64(den) / g}, nil
}

func gcd64(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// kaiserStageDelay returns half the length, in input frames, of the filter
// newKaiserStage designs for the same arguments.
func kaiserStageDelay(inputRateHz int, passband, stopband, attenuationDB float64) (int, error) {
	transition := stopband - passband
	if passband <= 0 || transition <= 0 {
		return 0, fmt.Errorf("passband %g Hz needs a transition below %g Hz", passband, stopband)
	}
	span := (attenuationDB - 7.95) / (14.36 * transition) * float64(inputRateHz) // input frames
	if span > kaiserMaxTaps {
		return 0, fmt.Errorf("resampling transition %.1f Hz is too narrow for %d Hz input", transition, inputRateHz)
	}
	return max(2, int(math.Ceil(span/2))), nil
}

// KaiserResamplerDelay returns the delay, in input frames, of the resampler
// that [NewKaiserPlanarResamplerAt] builds for the same rates, passband and
// attenuation, as the fraction num/den in lowest terms. One stage delays by
// half its length. Two stages add the delay of the second, which is half
// its length in intermediate frames, so the sum can be a fraction of an
// input frame. [PlanarResampler.Delay] reports it rounded to a whole frame.
func KaiserResamplerDelay(inputRateHz, outputRateHz, passbandHz int, attenuationDB float64) (num, den int64, err error) {
	if err := checkKaiserGeometry(inputRateHz, outputRateHz, passbandHz, 1, attenuationDB); err != nil {
		return 0, 0, err
	}
	lower, higher := min(inputRateHz, outputRateHz), max(inputRateHz, outputRateHz)
	nyquist := float64(lower) / 2
	passband := float64(passbandHz)
	if higher/2 < lower || lower > math.MaxInt/2 {
		half, err := kaiserStageDelay(inputRateHz, passband, nyquist, attenuationDB)
		return int64(half), 1, err
	}
	middle := lower + lower/2
	firstStop, secondStop := nyquist, float64(middle)-nyquist
	firstDB, secondDB := attenuationDB, attenuationDB+6
	if outputRateHz < inputRateHz {
		firstStop, secondStop = secondStop, firstStop
		firstDB, secondDB = secondDB, firstDB
	}
	first, err := kaiserStageDelay(inputRateHz, passband, firstStop, firstDB)
	if err != nil {
		return 0, 0, err
	}
	second, err := kaiserStageDelay(middle, passband, secondStop, secondDB)
	if err != nil {
		return 0, 0, err
	}
	num, den = cascadeDelay(first, second, inputRateHz, middle)
	return num, den, nil
}

// checkKaiserGeometry validates the arguments of [NewKaiserPlanarResampler].
func checkKaiserGeometry(inputRateHz, outputRateHz, passbandHz, channels int, attenuationDB float64) error {
	if inputRateHz <= 0 || outputRateHz <= 0 || channels <= 0 {
		return fmt.Errorf("invalid resampling geometry: %d Hz to %d Hz, %d channels", inputRateHz, outputRateHz, channels)
	}
	if attenuationDB < 21 || attenuationDB > 200 {
		return fmt.Errorf("resampling attenuation %g dB is outside 21 to 200", attenuationDB)
	}
	nyquist := float64(min(inputRateHz, outputRateHz)) / 2
	if passbandHz <= 0 || float64(passbandHz) >= nyquist {
		return fmt.Errorf("passband %d Hz needs a transition below %.1f Hz Nyquist", passbandHz, nyquist)
	}
	return nil
}

// newKaiserStage designs one polyphase filter. The response is flat to
// passband and attenuationDB down from stopband, in hertz.
func newKaiserStage(inputRateHz, outputRateHz int, passband, stopband float64, channels int, attenuationDB float64, offset resampleOffset) (*PlanarResampler, error) {
	half, err := kaiserStageDelay(inputRateHz, passband, stopband, attenuationDB)
	if err != nil {
		return nil, err
	}
	input := float64(inputRateHz)
	// Pad to a multiple of four with silent, oldest taps.
	window := (2*half + 3) &^ 3
	if channels > math.MaxInt/(2*window*8) {
		return nil, fmt.Errorf("resampling history is too large for %d channels", channels)
	}
	divisor := gcd(inputRateHz, outputRateHz)
	up, down := outputRateHz/divisor, inputRateHz/divisor
	phaseLimit := min(kaiserMaxPhases, kaiserMaxCoefficients/window)
	entries, intervals := up, up
	if up > phaseLimit {
		entries, intervals = phaseLimit, phaseLimit-1
	}
	r := &PlanarResampler{
		history: make([][]float64, channels),
		taps:    window,
		window:  window,
		up:      uint64(up),
		step:    uint64(down / up),
		stepRem: uint64(down % up),
		needed:  1,
		delay:   half,
		offset:  offset,
	}
	// Output k lies at offset + k*down/up input frames. In units of
	// 1/(up*den) of a frame, its fraction is den*phase + skew, where phase
	// counts in units of 1/up as without an offset and skew = up*num mod den
	// is the same for every output.
	scaled := uint64(up) * offset.num // below 2^63: up < 2^31, num < 2^32
	r.skew = scaled % offset.den
	r.phase = scaled / offset.den
	r.needed += offset.whole
	r.fracDen = uint64(up) * offset.den
	beta := 0.1102 * (attenuationDB - 8.7)
	cutoff := (stopband + passband) / (2 * input)
	small := entries*window*8 <= kaiserFloat64TableBytes
	var table []float32
	var table64 []float64
	if small {
		r.rows64 = make([][]float64, entries)
		table64 = make([]float64, entries*window)
	} else {
		r.rows = make([][]float32, entries)
		table = make([]float32, entries*window)
	}
	scratch := make([]float64, window)
	for phase := range entries {
		row := scratch
		if small {
			r.rows64[phase] = table64[phase*window : (phase+1)*window]
		} else {
			r.rows[phase] = table[phase*window : (phase+1)*window]
		}
		fraction := float64(phase) / float64(intervals)
		if entries == up {
			fraction = (float64(phase) + float64(r.skew)/float64(offset.den)) / float64(up)
		}
		var sum float64
		for i := range row {
			// The newest frame is last. It lies fraction after the previous
			// output position in input frames, and the kernel is centered
			// half frames earlier.
			newestFirst := window - 1 - i
			t := float64(newestFirst) + fraction - float64(half)
			row[i] = kaiserSinc(t, cutoff, half, beta)
			sum += row[i]
		}
		for i := range row {
			if small {
				r.rows64[phase][i] = row[i] / sum
			} else {
				r.rows[phase][i] = float32(row[i] / sum)
			}
		}
	}
	history := make([]float64, channels*2*window)
	for ch := range r.history {
		r.history[ch] = history[ch*2*window : (ch+1)*2*window]
	}
	return r, nil
}

// Delay returns the group delay of the filter in input frames: half the
// filter length.
func (r *PlanarResampler) Delay() int { return r.delay }

// writeKaiserFrame64 is writeKaiserFrame for a table of float64 rows.
func (r *PlanarResampler) writeKaiserFrame64(dst [][]float64, frame, index int, remainder uint64) {
	left := r.rows64[index][:r.window]
	if remainder == 0 {
		ch := 0
		for ; ch+2 <= len(r.history); ch += 2 {
			dst[ch][frame], dst[ch+1][frame] = dot2F64W64(
				r.history[ch][r.write:r.write+r.window],
				r.history[ch+1][r.write:r.write+r.window],
				left,
			)
		}
		if ch < len(r.history) {
			dst[ch][frame] = dotF64W64(r.history[ch][r.write:r.write+r.window], left)
		}
		return
	}
	right := r.rows64[index+1][:r.window]
	rightGain := float64(remainder) / float64(r.fracDen)
	leftGain := 1 - rightGain
	for ch, history := range r.history {
		samples := history[r.write : r.write+r.window]
		dst[ch][frame] = leftGain*dotF64W64(samples, left) + rightGain*dotF64W64(samples, right)
	}
}

// writeKaiserFrame writes output frame for every channel from the row
// at index, blended with the next row by remainder/up when the table is
// interpolated.
func (r *PlanarResampler) writeKaiserFrame(dst [][]float64, frame, index int, remainder uint64) {
	left := r.rows[index][:r.window]
	if remainder == 0 {
		// The next output reads the row after this phase advances.
		next := left
		if uint64(len(r.rows)) == r.up {
			phase := r.phase + r.stepRem
			if phase >= r.up {
				phase -= r.up
			}
			next = r.rows[phase][:r.window]
		}
		ch := 0
		for ; ch+2 <= len(r.history); ch += 2 {
			dst[ch][frame], dst[ch+1][frame] = dot2F64(
				r.history[ch][r.write:r.write+r.window],
				r.history[ch+1][r.write:r.write+r.window],
				left, next,
			)
		}
		if ch < len(r.history) {
			dst[ch][frame] = dotF64(r.history[ch][r.write:r.write+r.window], left)
		}
		return
	}
	right := r.rows[index+1][:r.window]
	rightGain := float64(remainder) / float64(r.fracDen)
	leftGain := 1 - rightGain
	for ch, history := range r.history {
		samples := history[r.write : r.write+r.window]
		dst[ch][frame] = leftGain*dotF64(samples, left) + rightGain*dotF64(samples, right)
	}
}

// dotF64Scalar returns the dot product of x with w. The length of w must be a
// multiple of four and x at least as long.
func dotF64Scalar(x []float64, w []float32) float64 {
	x = x[:len(w)]
	var a, b, c, d float64
	for i := 0; i+4 <= len(w); i += 4 {
		a += x[i] * float64(w[i])
		b += x[i+1] * float64(w[i+1])
		c += x[i+2] * float64(w[i+2])
		d += x[i+3] * float64(w[i+3])
	}
	return (a + b) + (c + d)
}

// dot2F64Scalar returns the dot products of x and y with w in one pass over w.
func dot2F64Scalar(x, y []float64, w []float32) (float64, float64) {
	x, y = x[:len(w)], y[:len(w)]
	var a0, a1, b0, b1 float64
	for i := 0; i+2 <= len(w); i += 2 {
		w0, w1 := float64(w[i]), float64(w[i+1])
		a0 += x[i] * w0
		a1 += x[i+1] * w1
		b0 += y[i] * w0
		b1 += y[i+1] * w1
	}
	return a0 + a1, b0 + b1
}

// dotScalarW64 is dotF64Scalar with float64 coefficients.
func dotScalarW64(x, w []float64) float64 {
	x = x[:len(w)]
	var a, b, c, d float64
	for i := 0; i+4 <= len(w); i += 4 {
		a += x[i] * w[i]
		b += x[i+1] * w[i+1]
		c += x[i+2] * w[i+2]
		d += x[i+3] * w[i+3]
	}
	return (a + b) + (c + d)
}

// dot2ScalarW64 is dot2F64Scalar with float64 coefficients.
func dot2ScalarW64(x, y, w []float64) (float64, float64) {
	x, y = x[:len(w)], y[:len(w)]
	var a0, a1, b0, b1 float64
	for i := 0; i+2 <= len(w); i += 2 {
		w0, w1 := w[i], w[i+1]
		a0 += x[i] * w0
		a1 += x[i+1] * w1
		b0 += y[i] * w0
		b1 += y[i+1] * w1
	}
	return a0 + a1, b0 + b1
}

// seekOffset positions a stage with an offset for an output frame. It
// returns the input frame of the newest history frame and the phase.
func (r *PlanarResampler) seekOffset(frame int64) (input uint64, phase uint64, err error) {
	// The position in units of 1/(up*den): (whole*den + num)*up + frame*down*den.
	down := r.step*r.up + r.stepRem
	pos := new(big.Int).SetUint64(r.offset.whole)
	pos.Mul(pos, new(big.Int).SetUint64(r.offset.den))
	pos.Add(pos, new(big.Int).SetUint64(r.offset.num))
	pos.Mul(pos, new(big.Int).SetUint64(r.up))
	step := new(big.Int).SetUint64(down)
	step.Mul(step, new(big.Int).SetUint64(r.offset.den))
	step.Mul(step, big.NewInt(frame))
	pos.Add(pos, step)
	in, rest := new(big.Int).QuoRem(pos, new(big.Int).SetUint64(r.fracDen), new(big.Int))
	if !in.IsUint64() || in.Uint64() > math.MaxInt64 {
		return 0, 0, fmt.Errorf("resampling seek frame %d overflows", frame)
	}
	return in.Uint64(), rest.Uint64() / r.offset.den, nil
}
