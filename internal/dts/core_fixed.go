package dts

import (
	"math"
	"slices"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

type fixedQMFConstants struct {
	cos16  [8][16]int64
	cos8   [8][8]int64
	post16 [16]int64
	post8  [8]int64
	gain   [2][16]int64
}

var fixedQMF = func() fixedQMFConstants {
	var c fixedQMFConstants
	q23 := func(v float64) int64 { return int64(math.Round(v * (1 << 23))) }
	for k := range 16 {
		angle := float64(2*k+1) * math.Pi / 32
		c.post16[k] = q23(.5 / math.Cos(angle/2))
		c.gain[0][k] = q23(.125 / math.Cos(angle/4))
		c.gain[1][k] = q23(-.125 / math.Sin(angle/4))
	}
	for k := range c.cos16 {
		angle := float64(2*k+1) * math.Pi / 32
		for i := range 16 {
			c.cos16[k][i] = q23(math.Cos(float64(i) * angle))
		}
	}
	for k := range 8 {
		angle := float64(2*k+1) * math.Pi / 16
		c.post8[k] = q23(.5 / math.Cos(angle/2))
		for i := range 8 {
			c.cos8[k][i] = q23(math.Cos(float64(i) * angle))
		}
	}
	// Integer coefficient corrections determined by reference impulse tests.
	// See CORE.md for verification and coefficient provenance.
	c.post16[11]++
	c.post16[12]++
	c.post16[13] += 2
	c.post16[14]++
	c.post8[5]++
	c.gain[1][0]--
	c.gain[1][1]--
	return c
}()

// The adjacent subband sums feed a 16-point type-IV cosine transform and
// a 16-point type-III transform split into two eight-point branches.
func modulateCoreFixed(source *[coreSubbands]int32, out *[coreSubbands]int32) {
	var v [coreSubbands]int64
	var magnitude int64
	for i, sample := range source {
		v[i] = int64(sample)
		magnitude += max(v[i], -v[i])
	}
	var shift uint
	if magnitude > 1<<22 {
		shift = 2
		for i := range v {
			v[i] = (v[i] + 2) >> 2
		}
	}
	var even, odd, adjacent [16]int64
	even[0] = v[0] + v[1]
	odd[0] = v[0]
	adjacent[0] = even[0]
	for i := 1; i < 16; i++ {
		even[i] = v[2*i] + v[2*i+1]
		odd[i] = v[2*i-1] + v[2*i]
		adjacent[i] = even[i-1] + even[i]
	}
	var b [16]int64
	for k, weights := range fixedQMF.cos8 {
		var ev, od int64
		for i, w := range weights {
			ev += odd[2*i] * w
			if i < 7 {
				w += weights[i+1]
			}
			od += odd[2*i+1] * w
		}
		symmetric := roundCoreQ23(ev)
		antisymmetric := roundCoreQ23(roundCoreQ23(od) * fixedQMF.post8[k])
		b[k], b[15-k] = symmetric+antisymmetric, symmetric-antisymmetric
	}
	for k, weights := range fixedQMF.cos16 {
		var ev, od int64
		for i := 0; i < 16; i += 2 {
			ev += adjacent[i] * weights[i]
			od += adjacent[i+1] * weights[i+1]
		}
		// The reflected DCT-III phase negates the odd sum after
		// rounding. This matters when that sum is exactly halfway.
		ev, od = roundCoreQ23(ev), roundCoreQ23(od)
		reflected := 15 - k
		a := roundCoreQ23((ev + od) * fixedQMF.post16[k])
		reverse := roundCoreQ23((ev - od) * fixedQMF.post16[reflected])
		out[k] = int32(roundCoreQ23((a+b[k])*fixedQMF.gain[0][k]) << shift)
		out[31-k] = int32(roundCoreQ23((a-b[k])*fixedQMF.gain[1][k]) << shift)
		out[reflected] = int32(roundCoreQ23((reverse+b[reflected])*fixedQMF.gain[0][reflected]) << shift)
		out[31-reflected] = int32(roundCoreQ23((reverse-b[reflected])*fixedQMF.gain[1][reflected]) << shift)
	}
}

type fixedCoreDecoder struct {
	qmf     [maxCoreCoded]fixedCoreWindow
	lfe     fixedCoreLFE
	history corePredictorHistory
	format  pcmformat.Format
	samples []int32
	planes  [maxCoreChannels][]int32
	scalars coreScalars
}

func (d *fixedCoreDecoder) decode(f Frame) (codecpcm.Block, error) {
	r, coding, err := readCoreCoding(f)
	if err != nil {
		return codecpcm.Block{}, err
	}
	history := d.history
	if !coding.keepPrediction {
		history = corePredictorHistory{}
	}
	scalars := &d.scalars
	if err := parseCoreScalars(r, coding, f.Samples, scalars, &history, true); err != nil {
		return codecpcm.Block{}, err
	}
	d.history = history
	d.format = f.Fmt
	channels := len(f.Fmt.Layout)
	size := channels * f.Samples
	d.samples = slices.Grow(d.samples[:0], size)[:size]
	planes := codecpcm.Planes(d.planes[:channels], d.samples, f.Samples, f.Samples)
	window := &coreFixedNonPerfectFIR
	if coding.perfect {
		window = &coreFixedPerfectFIR
	}
	for ch, index := range coding.planes[:coding.codedChannels()] {
		var input, modulated [coreSubbands]int32
		for i := range f.Samples / coreSubbands {
			for j, v := range scalars.primary[ch][i] {
				input[j] = int32(v)
			}
			modulateCoreFixed(&input, &modulated)
			d.qmf[ch].synthesize(&modulated, (*[coreSubbands]int32)(planes[index][i*coreSubbands:]), window)
		}
	}
	if coding.lfe {
		for i, v := range scalars.lfe[:f.Samples/lfeInterpolation] {
			d.lfe.synthesizeValue(int32(v), planes[coding.lfePlane][i*lfeInterpolation:])
		}
	}
	// Preserve the embedded center-surround fold for XLL residual synthesis.
	return codecpcm.Block{Int32: planes}, nil
}
