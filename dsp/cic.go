package dsp

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// MaxCICOrder is the largest supported CIC filter order.
const MaxCICOrder = 8

// CICDecimator is a cascaded integrator-comb decimator for mono integer
// PCM. It has order integrators at the input rate, a rate change by
// factor, and order combs at the output rate. The result is a multiplier-free
// lowpass whose response is a power of the Dirichlet kernel; see Hogenauer,
// "An economical class of digital filters for decimation and interpolation",
// IEEE Trans. ASSP 29(2), 1981.
//
// Integrators use wrapping 64-bit arithmetic, so the only input limit is
// that the true filter output (input peak times factor to the power of
// order) fits in an int64. The filter has linear phase with a group delay of
// order*(factor-1)/2 input frames and a DC gain of Gain.
type CICDecimator struct {
	order, factor int
	scale         float64
	integrators   [MaxCICOrder]int64
	combs         [MaxCICOrder]int64
	count         int
}

// NewCICDecimator returns a decimator that keeps one of every factor input
// frames after order-fold boxcar filtering. The output is multiplied by gain
// and divided by factor**order so that a constant input c produces c*gain.
func NewCICDecimator(order, factor int, gain float64) (*CICDecimator, error) {
	if order < 1 || order > MaxCICOrder {
		return nil, fmt.Errorf("dsp: CIC order %d is outside 1 to %d", order, MaxCICOrder)
	}
	if factor < 1 {
		return nil, fmt.Errorf("dsp: invalid CIC decimation factor %d", factor)
	}
	span := math.Pow(float64(factor), float64(order))
	if span > 1<<40 {
		return nil, errors.New("dsp: CIC gain is too large")
	}
	return &CICDecimator{order: order, factor: factor, scale: gain / span}, nil
}

// Order returns the number of integrator and comb sections.
func (c *CICDecimator) Order() int { return c.order }

// Factor returns the decimation factor.
func (c *CICDecimator) Factor() int { return c.factor }

// Delay returns the group delay in input frames. The output frame that
// completes an input group of factor frames lags its newest input by this
// delay.
func (c *CICDecimator) Delay() float64 {
	return float64(c.order) * float64(c.factor-1) / 2
}

// Reset clears the filter state, as if no input had been seen.
func (c *CICDecimator) Reset() {
	c.integrators = [MaxCICOrder]int64{}
	c.combs = [MaxCICOrder]int64{}
	c.count = 0
}

// Process appends the decimated frames for src to dst. It keeps its state
// across calls, so the result does not depend on how the input is split.
func (c *CICDecimator) Process(dst []float32, src []int32) []float32 {
	dst = slices.Grow(dst, (c.count+len(src))/c.factor)
	if c.order == 5 {
		return c.process5(dst, src)
	}
	for len(src) > 0 {
		n := min(c.factor-c.count, len(src))
		c.integrate(src[:n])
		src = src[n:]
		c.count += n
		if c.count < c.factor {
			break
		}
		c.count = 0
		value := c.integrators[c.order-1]
		for i := range c.order {
			value, c.combs[i] = value-c.combs[i], value
		}
		dst = append(dst, float32(float64(value)*c.scale))
	}
	return dst
}

func (c *CICDecimator) integrate(src []int32) {
	state := &c.integrators
	for _, x := range src {
		sum := int64(x)
		for i := range c.order {
			state[i] += sum
			sum = state[i]
		}
	}
}

// process5 is Process for order 5 with all sections held in registers
// for the whole call.
func (c *CICDecimator) process5(dst []float32, src []int32) []float32 {
	i0, i1, i2, i3, i4 := c.integrators[0], c.integrators[1], c.integrators[2], c.integrators[3], c.integrators[4]
	c0, c1, c2, c3, c4 := c.combs[0], c.combs[1], c.combs[2], c.combs[3], c.combs[4]
	count := c.count
	for len(src) > 0 {
		n := min(c.factor-count, len(src))
		for _, x := range src[:n] {
			i0 += int64(x)
			i1 += i0
			i2 += i1
			i3 += i2
			i4 += i3
		}
		src = src[n:]
		count += n
		if count < c.factor {
			break
		}
		count = 0
		v := i4
		v, c0 = v-c0, v
		v, c1 = v-c1, v
		v, c2 = v-c2, v
		v, c3 = v-c3, v
		v, c4 = v-c4, v
		dst = append(dst, float32(float64(v)*c.scale))
	}
	c.integrators[0], c.integrators[1], c.integrators[2], c.integrators[3], c.integrators[4] = i0, i1, i2, i3, i4
	c.combs[0], c.combs[1], c.combs[2], c.combs[3], c.combs[4] = c0, c1, c2, c3, c4
	c.count = count
	return dst
}

// CICResponse returns the magnitude response of an order-fold CIC filter
// with decimation factor at the normalized frequency nu, in cycles per output
// frame. It is 1 at DC and 0 at multiples of 1.
func CICResponse(order, factor int, nu float64) float64 {
	if nu == 0 || factor == 1 {
		return 1
	}
	x := math.Pi * nu
	return math.Pow(math.Abs(math.Sin(x)/(float64(factor)*math.Sin(x/float64(factor)))), float64(order))
}

// CICEqualizer designs a symmetric FIR that flattens the passband droop of
// an order-fold CIC decimator. The passband is given in cycles per output
// frame of the decimator. The result holds the center tap followed by one
// side of halfTaps taps, and sums to one with the mirror image. Taps are a
// least-squares fit of 1/CICResponse over the passband.
func CICEqualizer(order, factor int, passband float64, halfTaps int) ([]float64, error) {
	if order < 1 || factor < 1 || halfTaps < 1 || halfTaps > 16 || passband <= 0 || passband >= 0.5 {
		return nil, errors.New("dsp: invalid CIC equalizer parameters")
	}
	const points = 256
	// With c0 = 1 - 2*sum(c_i), the error at nu is
	// (H-1) + sum c_i * 2H*(cos(2*pi*i*nu)-1), which is linear in c_i.
	a := make([][]float64, halfTaps)
	for i := range a {
		a[i] = make([]float64, halfTaps+1)
	}
	for p := range points {
		nu := passband * float64(p) / (points - 1)
		h := CICResponse(order, factor, nu)
		basis := make([]float64, halfTaps)
		for i := range basis {
			basis[i] = 2 * h * (math.Cos(2*math.Pi*float64(i+1)*nu) - 1)
		}
		target := 1 - h
		for r := range halfTaps {
			for col := range halfTaps {
				a[r][col] += basis[r] * basis[col]
			}
			a[r][halfTaps] += basis[r] * target
		}
	}
	solved, err := solveLinear(a)
	if err != nil {
		return nil, err
	}
	taps := make([]float64, halfTaps+1)
	taps[0] = 1
	for i, c := range solved {
		taps[i+1] = c
		taps[0] -= 2 * c
	}
	return taps, nil
}

// solveLinear solves an augmented n by n+1 system by Gaussian elimination
// with partial pivoting.
func solveLinear(a [][]float64) ([]float64, error) {
	n := len(a)
	for col := range n {
		pivot := col
		for r := col + 1; r < n; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[pivot][col]) {
				pivot = r
			}
		}
		if math.Abs(a[pivot][col]) < 1e-300 {
			return nil, errors.New("dsp: singular filter design system")
		}
		a[col], a[pivot] = a[pivot], a[col]
		for r := col + 1; r < n; r++ {
			f := a[r][col] / a[col][col]
			for k := col; k <= n; k++ {
				a[r][k] -= f * a[col][k]
			}
		}
	}
	x := make([]float64, n)
	for r := n - 1; r >= 0; r-- {
		sum := a[r][n]
		for k := r + 1; k < n; k++ {
			sum -= a[r][k] * x[k]
		}
		x[r] = sum / a[r][r]
	}
	return x, nil
}
