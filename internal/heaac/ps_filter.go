package heaac

import (
	"math"
	"math/cmplx"
)

const psHybridBands = 91

type psBand struct {
	qmf, param int
	conjugated bool
	delay      int
	rotate     complex128
	linkRotate [3]complex128
	linkGain   [3]float64
}

type psHybridFilter struct {
	qmf, output int
	taps        [13]complex128
}

type psLayout struct {
	bands   []psBand
	filters []psHybridFilter
	lowQMF  int
	split   int
	params  int
}

var (
	// Tables 8.37 and 8.38. The second half mirrors the first half.
	psNarrow8 = [7]float64{
		.00746082949812, .02270420949825, .04546865930473,
		.07266113929591, .09885108575264, .11793710567217, .125,
	}
	psNarrow2 = [7]float64{0, .01899487526049, 0, -.07293139167538, 0, .30596630545168, .5}
	psWide12  = [7]float64{
		.04081179924692, .03812810994926, .05144908135699,
		.06399831151592, .07428313801106, .08100347892914, .08333333333333,
	}
	psWide8 = [7]float64{
		.01565675600122, .03752716391991, .05417891378782,
		.08417044116767, .10307344158036, .12222452249753, .125,
	}
	psWide4 = [7]float64{
		-.05908211155639, -.04871498374946, 0, .07778723915851,
		.16486303567403, .23279856662996, .25,
	}

	// Tables 8.40 and 8.41. Unsplit QMF centers are qmf+1/2.
	psNarrowCenters = [10]float64{
		-3.0 / 8, -1.0 / 8, 1.0 / 8, 3.0 / 8, 5.0 / 8, 7.0 / 8,
		5.0 / 4, 7.0 / 4, 9.0 / 4, 11.0 / 4,
	}
	psWideCenters = [32]float64{
		1.0 / 12, 3.0 / 12, 5.0 / 12, 7.0 / 12, 9.0 / 12, 11.0 / 12,
		13.0 / 12, 15.0 / 12, 17.0 / 12, -5.0 / 12, -3.0 / 12, -1.0 / 12,
		17.0 / 8, 19.0 / 8, 5.0 / 8, 7.0 / 8, 9.0 / 8, 11.0 / 8, 13.0 / 8, 15.0 / 8,
		9.0 / 4, 11.0 / 4, 13.0 / 4, 7.0 / 4, 17.0 / 4, 11.0 / 4,
		13.0 / 4, 15.0 / 4, 17.0 / 4, 19.0 / 4, 21.0 / 4, 15.0 / 4,
	}

	// Tables 8.48 and 8.49. A separate list identifies conjugated bands.
	psNarrowParams = [71]int{
		1, 0, 0, 1, 2, 3, 4, 5, 6, 7,
		8, 9, 10, 11, 12, 13, 14, 14, 15, 15, 15,
		16, 16, 16, 16, 17, 17, 17, 17, 17,
		18, 18, 18, 18, 18, 18, 18, 18, 18, 18, 18, 18,
		19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19,
		19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19, 19,
	}
	psWideParams = [91]int{
		0, 1, 2, 3, 4, 5, 6, 6, 7, 2, 1, 0,
		10, 10, 4, 5, 6, 7, 8, 9,
		10, 11, 12, 9, 14, 11, 12, 13, 14, 15, 16, 13,
		16, 17, 18, 19, 20, 21, 22, 22, 23, 23, 24, 24, 25, 25, 26, 26,
		27, 27, 27, 28, 28, 28, 29, 29, 29, 30, 30, 30, 31, 31, 31, 31,
		32, 32, 32, 32, 33, 33, 33, 33, 33, 33, 33, 33, 33, 33, 33, 33,
		33, 33, 33, 33, 33, 33, 33, 33, 33, 33, 33,
	}

	psAllPassGains  = [...]float64{.65143905753106, .56471812200776, .48954165955695}
	psAllPassPhases = [...]float64{.43, .75, .347}
	psAllPassDelay  = [...]int{3, 4, 5}

	psNarrow = makePSLayout(false)
	psWide   = makePSLayout(true)
)

func makePSLayout(wide bool) psLayout {
	layout := psLayout{lowQMF: 3, split: 10, params: 20}
	indices := psNarrowParams[:]
	centers := psNarrowCenters[:]
	allpass, short := 30, 42
	negative := []int{0, 1}
	if wide {
		layout.lowQMF, layout.split, layout.params = 5, 32, 34
		indices, centers = psWideParams[:], psWideCenters[:]
		allpass, short = 50, 62
		negative = []int{9, 10, 11}
	}
	layout.bands = make([]psBand, len(indices))
	for i, parameter := range indices {
		band := &layout.bands[i]
		band.param = parameter
		var center float64
		if i >= layout.split {
			band.qmf = layout.lowQMF + i - layout.split
			center = float64(band.qmf) + .5
		} else {
			center = centers[i]
		}
		switch {
		case i < allpass:
			band.delay = 2
			band.rotate = cmplx.Rect(1, -.39*math.Pi*center)
			slope := 1 - .05*float64(max(0, i-layout.split))
			for j, q := range psAllPassPhases {
				band.linkRotate[j] = cmplx.Rect(1, -q*math.Pi*center)
				band.linkGain[j] = psAllPassGains[j] * max(0, slope)
			}
		case i < short:
			band.delay = 14
		default:
			band.delay = 1
		}
	}
	for _, i := range negative {
		layout.bands[i].conjugated = true
	}

	if wide {
		layout.addSplit(0, &psWide12, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, false)
		layout.addSplit(1, &psWide8, []int{12, 13, 14, 15, 16, 17, 18, 19}, false)
		for qmf := 2; qmf < 5; qmf++ {
			first := 20 + 4*(qmf-2)
			layout.addSplit(qmf, &psWide4, []int{first, first + 1, first + 2, first + 3}, false)
		}
	} else {
		// Figure 8.20 combines the two highest positive/negative
		// frequency pairs and orders the two real splits by QMF parity.
		layout.addSplit(0, &psNarrow8, []int{2, 3, 4, 5, 5, 4, 0, 1}, false)
		layout.addSplit(1, &psNarrow2, []int{7, 6}, true)
		layout.addSplit(2, &psNarrow2, []int{8, 9}, true)
	}
	return layout
}

func (l *psLayout) addSplit(qmf int, kernel *[7]float64, output []int, realFilter bool) {
	for subband, dst := range output {
		l.bands[dst].qmf = qmf
		filter := psHybridFilter{qmf: qmf, output: dst}
		step := 2 * math.Pi / float64(len(output))
		for tap := range filter.taps {
			offset := 6 - tap
			gain := kernel[min(tap, 12-tap)]
			if realFilter {
				filter.taps[tap] = complex(gain*math.Cos(step*float64(subband*offset)), 0)
			} else {
				filter.taps[tap] = cmplx.Rect(gain, step*(float64(subband)+.5)*float64(offset))
			}
		}
		l.filters = append(l.filters, filter)
	}
}

func (l *psLayout) analyze(
	dst *[psHybridBands]complex128, row *[64]complex128, history [][5]complex128,
) {
	copy(dst[l.split:], row[l.lowQMF:])
	for _, filter := range l.filters {
		var sample complex128
		for i, tap := range filter.taps {
			sample += tap * history[i][filter.qmf]
		}
		dst[filter.output] += sample
	}
}

// psDecorrelator implements the all-pass cascade and upper-band delays in
// 8.6.4.5. Each cascade link saves one delayed recurrence per hybrid band.
type psDecorrelator struct {
	slot                    int
	peak, power, difference [psMaxBands]float64
	input                   [psHybridBands][14]complex128
	link                    [psHybridBands][3][5]complex128
}

// clearAbove removes delayed signal above the top SBR band as required by
// Annex 8.A. The bands are stored in ascending QMF order.
func (d *psDecorrelator) clearAbove(layout *psLayout, upperQMF int) {
	for i, band := range layout.bands {
		if band.qmf >= upperQMF {
			clear(d.input[i:])
			clear(d.link[i:])
			return
		}
	}
}

func (d *psDecorrelator) gains(l *psLayout, src *[psHybridBands]complex128) [psMaxBands]float64 {
	var power, gain [psMaxBands]float64
	for i, band := range l.bands {
		x := src[i]
		power[band.param] += real(x)*real(x) + imag(x)*imag(x)
	}
	for i, value := range power[:l.params] {
		const (
			decay  = .76592833836465
			smooth = .25
			impact = 1.5
		)
		d.peak[i] = max(value, decay*d.peak[i])
		d.power[i] += smooth * (value - d.power[i])
		d.difference[i] += smooth * (d.peak[i] - value - d.difference[i])
		gain[i] = 1
		if limit := impact * d.difference[i]; limit > d.power[i] {
			gain[i] = d.power[i] / limit
		}
	}
	return gain
}

func (d *psDecorrelator) filter(i int, band *psBand, x complex128) complex128 {
	input := &d.input[i]
	y := input[(d.slot+len(input)-band.delay)%len(input)]
	input[d.slot%len(input)] = x
	if band.delay == 2 {
		y *= band.rotate
		for j, delay := range psAllPassDelay {
			state := &d.link[i][j][d.slot%delay]
			gain := complex(band.linkGain[j], 0)
			next := *state*band.linkRotate[j] - gain*y
			*state = y + gain*next
			y = next
		}
	}
	return y
}

func (d *psDecorrelator) advance() {
	// All rings wrap together after the LCM of 14, 3, 4 and 5 slots.
	d.slot = (d.slot + 1) % 420
}
