package heaac

import (
	"math"
	"math/cmplx"
)

type psMatrix [4]complex128

type psMixState struct {
	bands      int
	previous   [psMaxBands]psMatrix
	ipdHistory [2][psMaxBands]int
	opdHistory [2][psMaxBands]int
}

var (
	psCoarseDB = [...]int{0, 2, 4, 7, 10, 14, 18, 25}
	psFineDB   = [...]int{0, 2, 4, 6, 8, 10, 13, 16, 19, 22, 25, 30, 35, 40, 45, 50}
	psRho      = [...]float64{1, .937, .84118, .60092, .36764, 0, -.589, -1}
)

// mapPSTo34 and mapPSTo20 implement Tables 8.45 and 8.46. Integer indices are
// truncated before dequantization. Mix coefficients use the same maps in
// complex floating-point arithmetic.
func mapPSTo34[T int | complex128](x [psMaxBands]T) [psMaxBands]T {
	return [psMaxBands]T{
		x[0], (x[0] + x[1]) / 2, x[1], x[2], (x[2] + x[3]) / 2, x[3],
		x[4], x[4], x[5], x[5], x[6], x[7], x[8], x[8], x[9], x[9], x[10],
		x[11], x[12], x[13], x[14], x[14], x[15], x[15], x[16], x[16],
		x[17], x[17], x[18], x[18], x[18], x[18], x[19], x[19],
	}
}

func mapPSTo20[T int | complex128](x [psMaxBands]T) [psMaxBands]T {
	return [psMaxBands]T{
		(2*x[0] + x[1]) / 3, (x[1] + 2*x[2]) / 3, (2*x[3] + x[4]) / 3, (x[4] + 2*x[5]) / 3,
		(x[6] + x[7]) / 2, (x[8] + x[9]) / 2, x[10], x[11], (x[12] + x[13]) / 2,
		(x[14] + x[15]) / 2, x[16], x[17], x[18], x[19], (x[20] + x[21]) / 2,
		(x[22] + x[23]) / 2, (x[24] + x[25]) / 2, (x[26] + x[27]) / 2,
		(x[28] + x[29] + x[30] + x[31]) / 4, (x[32] + x[33]) / 2,
	}
}

func mapPSIndices(x [psMaxBands]int, count, bands int) [psMaxBands]int {
	if count == 0 || count == bands {
		return x
	}
	if count == 10 || count == 5 {
		for i := count - 1; i >= 0; i-- {
			x[2*i], x[2*i+1] = x[i], x[i]
		}
	}
	if bands == 34 && count != 17 {
		return mapPSTo34(x)
	}
	return x
}

func (m *psMixState) setBands(bands int) bool {
	if m.bands == bands {
		return false
	}
	if m.bands == 0 {
		for i := range bands {
			m.previous[i] = psMatrix{1, 1, 0, 0}
		}
	} else {
		for term := range 4 {
			var column [psMaxBands]complex128
			for i, matrix := range m.previous {
				column[i] = matrix[term]
			}
			if bands == 34 {
				column = mapPSTo34(column)
			} else {
				column = mapPSTo20(column)
			}
			for i, value := range column {
				m.previous[i][term] = value
			}
		}
	}
	m.bands = bands
	m.ipdHistory = [2][psMaxBands]int{}
	m.opdHistory = [2][psMaxBands]int{}
	return true
}

func (m *psMixState) coefficients(f *psFrame, e int) [psMaxBands]psMatrix {
	v := &f.values[e]
	iid := mapPSIndices(v.iid, psParameterCount[f.header.iidMode], m.bands)
	icc := mapPSIndices(v.icc, psParameterCount[f.header.iccMode], m.bands)
	ipd := mapPSIndices(v.ipd, psPhaseCount[f.header.iidMode], m.bands)
	opd := mapPSIndices(v.opd, psPhaseCount[f.header.iidMode], m.bands)
	iidDB := psCoarseDB[:]
	if f.header.iidMode >= 3 {
		iidDB = psFineDB[:]
	}
	phaseBands := 11
	if m.bands == 34 {
		phaseBands = 17
	}
	var out [psMaxBands]psMatrix
	for b := range m.bands {
		index := iid[b]
		db := iidDB[absPS(index)]
		if index < 0 {
			db = -db
		}
		c := math.Pow(10, float64(db)/20)
		rho := psRho[icc[b]]
		if f.header.icc && f.header.iccMode >= 3 {
			out[b] = psMixB(c, rho)
		} else {
			out[b] = psMixA(c, rho)
		}
		if f.phase && b < phaseBands {
			phiIPD := psPhase(m.ipdHistory[0][b], m.ipdHistory[1][b], ipd[b])
			phiOPD := psPhase(m.opdHistory[0][b], m.opdHistory[1][b], opd[b])
			left := cmplx.Rect(1, phiOPD)
			right := cmplx.Rect(1, phiOPD-phiIPD)
			out[b][0] *= left
			out[b][1] *= right
			out[b][2] *= left
			out[b][3] *= right
		}
	}
	m.ipdHistory[0], m.ipdHistory[1] = m.ipdHistory[1], ipd
	m.opdHistory[0], m.opdHistory[1] = m.opdHistory[1], opd
	return out
}

func absPS(i int) int {
	return max(i, -i)
}

func psMixA(c, rho float64) psMatrix {
	right := math.Sqrt(2 / (1 + c*c))
	left := c * right
	alpha := math.Acos(rho) / 2
	beta := alpha * (right - left) / math.Sqrt2
	sl, cl := math.Sincos(alpha + beta)
	sr, cr := math.Sincos(beta - alpha)
	return psMatrix{complex(cl*left, 0), complex(cr*right, 0), complex(sl*left, 0), complex(sr*right, 0)}
}

func psMixB(c, rho float64) psMatrix {
	rho = max(.05, rho)
	alpha := math.Atan2(2*c*rho, c*c-1) / 2
	denominator := c + 1/c
	mu := math.Sqrt(max(0, 1+4*(rho*rho-1)/(denominator*denominator)))
	gamma := math.Atan(math.Sqrt((1 - mu) / (1 + mu)))
	sa, ca := math.Sincos(alpha)
	sg, cg := math.Sincos(gamma)
	return psMatrix{
		complex(math.Sqrt2*ca*cg, 0), complex(math.Sqrt2*sa*cg, 0),
		complex(-math.Sqrt2*sa*sg, 0), complex(math.Sqrt2*ca*sg, 0),
	}
}

func psPhase(old, previous, current int) float64 {
	return cmplx.Phase(
		cmplx.Rect(.25, float64(old)*math.Pi/4) +
			cmplx.Rect(.5, float64(previous)*math.Pi/4) +
			cmplx.Rect(1, float64(current)*math.Pi/4),
	)
}

// apply renders the stereo mix into zeroed scratch provided by the caller.
// It returns the mono input for both outputs while stereo parameters sync.
func (p *psDecoder) apply(
	dst *[2][sbrSlots][64]complex128,
	x *[sbrSlots][64]complex128, ahead *[6][5]complex128, have bool, upperQMF int,
) (left, right *[sbrSlots][64]complex128) {
	var input [sbrSlots + 12][5]complex128
	copy(input[:6], p.inputHistory[:])
	for n := range x {
		copy(input[n+6][:], x[n][:5])
	}
	copy(p.inputHistory[:], input[sbrSlots:sbrSlots+6])
	if ahead != nil {
		copy(input[sbrSlots+6:], ahead[:])
	}

	if !have || !p.ready {
		p.lastFrame = false
		return x, x
	}
	f := &p.frame
	wide := f.header.iid && psParameterCount[f.header.iidMode] == 34 ||
		f.header.icc && psParameterCount[f.header.iccMode] == 34
	if !f.header.iid && !f.header.icc {
		wide = p.mix.bands == 34
	}

	layout := &psNarrow
	if wide {
		layout = &psWide
	}
	changed := p.mix.setBands(layout.params)
	if !p.lastFrame || changed {
		p.decor = psDecorrelator{}
	} else {
		p.decor.clearAbove(layout, upperQMF)
	}
	p.lastFrame = true

	left, right = &dst[0], &dst[1]
	start := 0
	if f.count == 0 && !f.phase {
		p.mix.previous = p.mix.coefficients(f, 0)
	}
	for e := range f.count {
		end := f.end[e]
		target := p.mix.coefficients(f, e)
		for n := start; n < end; n++ {
			weight := float64(n-start+1) / float64(end-start)
			p.mixSlot(layout, weight, &target, &x[n], input[n:n+13], &left[n], &right[n])
		}
		p.mix.previous = target
		start = end
	}
	for n := start; n < sbrSlots; n++ {
		p.mixSlot(layout, 0, &p.mix.previous, &x[n], input[n:n+13], &left[n], &right[n])
	}
	return left, right
}

func (p *psDecoder) mixSlot(
	layout *psLayout, weight float64, target *[psMaxBands]psMatrix,
	row *[64]complex128, history [][5]complex128, left, right *[64]complex128,
) {
	var hybrid [psHybridBands]complex128
	layout.analyze(&hybrid, row, history)
	gains := p.decor.gains(layout, &hybrid)
	for i, band := range layout.bands {
		mono := hybrid[i]
		decor := p.decor.filter(i, &band, mono) * complex(gains[band.param], 0)
		var mix psMatrix
		for term, previous := range p.mix.previous[band.param] {
			mix[term] = previous + complex(weight, 0)*(target[band.param][term]-previous)
			if band.conjugated {
				mix[term] = cmplx.Conj(mix[term])
			}
		}
		left[band.qmf] += mix[0]*mono + mix[2]*decor
		right[band.qmf] += mix[1]*mono + mix[3]*decor
	}
	p.decor.advance()
}
