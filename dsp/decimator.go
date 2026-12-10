package dsp

import (
	"fmt"
	"math"
)

// DecimationProfile selects the input and output sample rate and the band
// that must survive filtering. Equal rates leave PCM unmodified. For unequal
// rates the stopband begins at the output Nyquist frequency.
type DecimationProfile struct {
	InputHz    int
	OutputHz   int
	PassbandHz int
}

// Decimator applies an anti-alias filter before reducing the stereo sample
// rate, keeping filter history and phase across Process calls. Use one
// Decimator per stream.
type Decimator struct {
	outputHz int
	up, down int
	weights  []Stereo
	history  []Stereo
	write    int
	phase    int
	taps     int
	priming  int
}

// NewDecimator prepares a unity-gain polyphase Blackman-windowed sinc filter.
// The output rate cannot exceed the input rate and its Nyquist must be above
// the requested passband. Filter storage is limited to 65,536 coefficient pairs.
func NewDecimator(profile DecimationProfile) (*Decimator, error) {
	if profile.InputHz <= 0 || profile.OutputHz <= 0 || profile.OutputHz > profile.InputHz {
		return nil, fmt.Errorf("invalid decimation rates: %d Hz to %d Hz", profile.InputHz, profile.OutputHz)
	}
	nyquist := float64(profile.OutputHz) / 2
	if profile.PassbandHz <= 0 || float64(profile.PassbandHz) >= nyquist {
		return nil, fmt.Errorf(
			"passband %d Hz needs a transition below %.1f Hz output Nyquist",
			profile.PassbandHz,
			nyquist,
		)
	}
	divisor := gcd(profile.InputHz, profile.OutputHz)
	d := &Decimator{
		outputHz: profile.OutputHz,
		up:       profile.OutputHz / divisor,
		down:     profile.InputHz / divisor,
	}
	if d.up == d.down {
		return d, nil
	}

	// Six input sample rates per hertz of transition leave the Blackman
	// main lobe inside the transition between passband and stopband.
	transition := nyquist - float64(profile.PassbandHz)
	width := math.Ceil(6 * float64(profile.InputHz) / transition)
	if width > 4094 {
		return nil, fmt.Errorf("decimation transition %.1f Hz is too narrow", transition)
	}
	taps := int(width) | 1
	d.taps = taps + 1 // Reserve a zero coefficient to complete the last vector.
	if d.up > 65536/d.taps {
		return nil, fmt.Errorf("decimation rates require too many filter phases: %d", d.up)
	}
	cutoff := (nyquist + float64(profile.PassbandHz)) / (2 * float64(profile.InputHz))
	d.weights = make([]Stereo, d.up*d.taps)
	d.history = make([]Stereo, 2*d.taps)
	for phase := range d.up {
		start := phase * d.taps
		designFIR(d.weights[start:start+taps], cutoff, float64(phase)/float64(d.up))
	}
	return d, nil
}

func designFIR(taps []Stereo, cutoff, fraction float64) {
	var sum float64
	for i := range taps {
		weight := blackmanSincWeight(i, len(taps), cutoff, fraction)
		taps[i][0] = float32(weight)
		sum += weight
	}
	for i := range taps {
		weight := float32(float64(taps[i][0]) / sum)
		taps[i] = Stereo{weight, weight}
	}
}

func blackmanSincWeight(i, taps int, cutoff, fraction float64) float64 {
	offset := float64(i-taps/2) - fraction
	weight := 2 * cutoff
	if offset != 0 {
		weight = math.Sin(2*math.Pi*cutoff*offset) / (math.Pi * offset)
	}
	angle := 2 * math.Pi * float64(i) / float64(taps-1)
	return weight * (0.42 - 0.5*math.Cos(angle) + 0.08*math.Cos(2*angle))
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// OutputHz returns the sample rate produced by Process.
func (d *Decimator) OutputHz() int {
	return d.outputHz
}

// Reset discards the filter history and phase, for example after a capture gap.
func (d *Decimator) Reset() {
	clear(d.history)
	d.write, d.phase, d.priming = 0, 0, 0
}

// SeekFrame positions the filter for an output frame. seekInput positions
// the source at the first input frame required to rebuild the filter history.
func (d *Decimator) SeekFrame(frame int64, seekInput func(int64) error) error {
	start, needed, phase, err := resamplingSeek(frame, uint64(d.up), uint64(d.down), max(1, d.taps))
	if err != nil {
		return err
	}
	if err := seekInput(start); err != nil {
		return err
	}
	d.Reset()
	d.phase, d.priming = int(phase), needed-1
	return nil
}

// Process consumes src and returns the number of frames written to dst.
// A destination as long as src is sufficient. Exact in-place operation is
// supported. Call Reset before passing PCM from a discontinuous stream. It
// panics if dst is too short for the frames written.
func (d *Decimator) Process(dst, src []Stereo) int {
	if d.up == d.down {
		if len(dst) < len(src) {
			panic("dsp: decimator destination is too small")
		}
		return copy(dst, src)
	}

	count := 0
	for _, frame := range src {
		// Duplicate the circular history so each FIR window is contiguous.
		d.history[d.write] = frame
		d.history[d.write+d.taps] = frame
		d.write++
		if d.write == d.taps {
			d.write = 0
		}
		if d.priming > 0 {
			d.priming--
			continue
		}
		if d.phase < d.up {
			start := d.phase * d.taps
			dst[count] = convolve(d.history[d.write:d.write+d.taps], d.weights[start:start+d.taps])
			count++
			d.phase += d.down - d.up
		} else {
			d.phase -= d.up
		}
	}
	return count
}
