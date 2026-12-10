package sid

import (
	"fmt"
	"math"
	"os"
	"sort"
	"testing"
)

// Fitting of the analog parameters against libresidfp (black box). Gated on
// BEATGLOW_SIDREF and BEATGLOW_SIDFIT=1. Each fit prints the parameters it
// found; they are then copied into analogDefaults by hand.

// fitParam is one adjustable number.
type fitParam struct {
	name string
	ptr  *float64
	step float64
}

// nelderMead minimizes f over x in place and returns the best value.
func nelderMead(x []float64, steps []float64, f func([]float64) float64, iters int) float64 {
	n := len(x)
	pts := make([][]float64, n+1)
	val := make([]float64, n+1)
	for i := range pts {
		pts[i] = append([]float64(nil), x...)
		if i > 0 {
			pts[i][i-1] += steps[i-1]
		}
		val[i] = f(pts[i])
	}
	idx := make([]int, n+1)
	for it := 0; it < iters; it++ {
		for i := range idx {
			idx[i] = i
		}
		sort.Slice(idx, func(a, b int) bool { return val[idx[a]] < val[idx[b]] })
		np := make([][]float64, n+1)
		nv := make([]float64, n+1)
		for i, j := range idx {
			np[i], nv[i] = pts[j], val[j]
		}
		pts, val = np, nv
		cen := make([]float64, n)
		for i := 0; i < n; i++ {
			for j := 0; j < n; j++ {
				cen[j] += pts[i][j] / float64(n)
			}
		}
		try := func(k float64) ([]float64, float64) {
			p := make([]float64, n)
			for j := range p {
				p[j] = cen[j] + k*(pts[n][j]-cen[j])
			}
			return p, f(p)
		}
		r, rv := try(-1)
		switch {
		case rv < val[0]:
			e, ev := try(-2)
			if ev < rv {
				r, rv = e, ev
			}
			pts[n], val[n] = r, rv
		case rv < val[n-1]:
			pts[n], val[n] = r, rv
		default:
			c, cv := try(0.5)
			if rv < val[n] {
				c, cv = try(-0.5)
			}
			if cv < val[n] {
				pts[n], val[n] = c, cv
			} else {
				for i := 1; i <= n; i++ {
					for j := range pts[i] {
						pts[i][j] = pts[0][j] + 0.5*(pts[i][j]-pts[0][j])
					}
					val[i] = f(pts[i])
				}
			}
		}
	}
	best := 0
	for i := range val {
		if val[i] < val[best] {
			best = i
		}
	}
	copy(x, pts[best])
	return val[best]
}

// scenario is one register log with the reference output for both models.
type scenario struct {
	name  string
	log   *refLog
	total uint64
	from  int // compare from this cycle on
	to    int // up to this cycle (0: the end)
	ref   [2][]float64
	w     float64
}

func loadScenarios(t *testing.T, filter bool, list []*scenario) {
	for _, s := range list {
		for _, m := range []Model{Model6581, Model8580} {
			s.ref[m] = refRun(t, m, filter, s.log, s.total)
		}
	}
}

// mse is the mean squared difference between our output and the reference.
func (s *scenario) mse(m Model, mx Mixer) float64 {
	our := ourRun(m, mx, s.log, s.total)
	to := int(s.total)
	if s.to > 0 {
		to = s.to
	}
	var e float64
	for i := s.from; i < to; i++ {
		d := our[i] - s.ref[m][i]
		e += d * d
	}
	return e / float64(to-s.from)
}

// runFit adjusts the parameters of one model and returns the final RMS.
func runFit(t *testing.T, m Model, list []*scenario, set func(*analogParams) []fitParam, iters int) {
	base := analogDefaults[m]
	pp := base
	ps := set(&pp)
	x := make([]float64, len(ps))
	st := make([]float64, len(ps))
	for i, p := range ps {
		x[i], st[i] = *p.ptr, p.step
	}
	f := func(v []float64) float64 {
		q := base
		qs := set(&q)
		for i := range qs {
			*qs[i].ptr = v[i]
		}
		mx := NewAnalogMixer(m)
		mx.setParams(q)
		var e float64
		for _, s := range list {
			mx.reset()
			e += s.w * s.mse(m, mx)
		}
		return math.Sqrt(e / float64(len(list)))
	}
	before := f(x)
	best := nelderMead(x, st, f, iters)
	t.Logf("%v fit: rms %.5f -> %.5f", m, before, best)
	for i, p := range ps {
		t.Logf("  %s = %.6g", p.name, x[i])
	}
}

func fitEnabled(t *testing.T) {
	refDir(t)
	if os.Getenv("BEATGLOW_SIDFIT") == "" {
		t.Skip("BEATGLOW_SIDFIT not set")
	}
}

// staticScenarios are constant inputs (wave 0 or $fff, envelope 0 or 255) through
// all routes, modes and volumes. They fix the DC structure.
func staticScenarios() []*scenario {
	var out []*scenario
	add := func(name string, hi bool, env, route, mode, vol, fc, res int) {
		l := &refLog{}
		l.w(0, 21, fc&7)
		l.w(0, 22, fc>>3)
		l.w(0, 23, route|res<<4)
		l.w(0, 24, mode<<4|vol)
		l.w(0, 5, 0)
		l.w(0, 6, env<<4)
		ctrl := 0x01
		if hi {
			ctrl = 0x41
		}
		l.w(0, 4, ctrl)
		out = append(out, &scenario{name: name, log: l, total: 14000, from: 12500, w: 1})
	}
	for _, vol := range []int{0, 2, 5, 8, 11, 15} {
		add(fmt.Sprintf("silent v%d", vol), false, 0, 0, 0, vol, 0x400, 0)
		add(fmt.Sprintf("lo v%d", vol), false, 15, 0, 0, vol, 0x400, 0)
		add(fmt.Sprintf("hi v%d", vol), true, 15, 0, 0, vol, 0x400, 0)
	}
	for _, mode := range []int{0, 1, 2, 4, 5, 7, 8, 9} {
		for _, route := range []int{0, 1, 7} {
			for _, hi := range []bool{false, true} {
				add(fmt.Sprintf("route%d mode%d hi=%v", route, mode, hi), hi, 15, route, mode, 15, 0x400, 0)
			}
		}
	}
	return out
}

func TestFitStatic(t *testing.T) {
	fitEnabled(t)
	list := staticScenarios()
	// A volume step with a long tail fixes the board filter.
	l := &refLog{}
	l.w(0, 24, 0)
	l.w(0, 5, 0)
	l.w(0, 6, 0xf0)
	l.w(0, 4, 0x41)
	l.w(20000, 24, 15)
	list = append(list, &scenario{name: "volume step", log: l, total: 300000, from: 19000, w: 20})
	loadScenarios(t, true, list)
	for _, m := range []Model{Model6581, Model8580} {
		runFit(t, m, list, func(p *analogParams) []fitParam {
			return []fitParam{
				{"vEnv", &p.vEnv, 0.01}, {"inDC", &p.inDC, 0.01}, {"outDC", &p.outDC, 0.01},
				{"dcLP", &p.dcLP, 0.01}, {"dcBP", &p.dcBP, 0.01}, {"dcHP", &p.dcHP, 0.01},
			}
		}, 400)
	}
}

func TestReportStatic(t *testing.T) {
	fitEnabled(t)
	list := staticScenarios()
	loadScenarios(t, true, list)
	for _, m := range []Model{Model6581, Model8580} {
		reportScenarios(t, m, list, analogDefaults[m])
	}
}

// reportScenarios prints the mean level of reference and model per scenario.
func reportScenarios(t *testing.T, m Model, list []*scenario, p analogParams) {
	mx := NewAnalogMixer(m)
	mx.setParams(p)
	for _, s := range list {
		mx.reset()
		our := ourRun(m, mx, s.log, s.total)
		to := int(s.total)
		t.Logf("%v %-28s ref %8.4f our %8.4f diff %8.4f", m, s.name, meanOf(s.ref[m], s.from, to), meanOf(our, s.from, to), meanOf(our, s.from, to)-meanOf(s.ref[m], s.from, to))
	}
}

// sweepLog builds a log with voice 1 playing one source through the filter.
// src is "noise" or a pulse of freq reg value.
func sweepLog(ctrl, freq, route, mode, fc, res, vol, env int) *refLog {
	l := &refLog{}
	l.w(0, 21, fc&7)
	l.w(0, 22, fc>>3)
	l.w(0, 23, route|res<<4)
	l.w(0, 24, mode<<4|vol)
	l.w(0, 0, freq&0xff)
	l.w(0, 1, freq>>8)
	l.w(0, 2, 0)
	l.w(0, 3, 0x08)
	l.w(0, 5, 0)
	l.w(0, 6, env<<4)
	l.w(0, 4, ctrl)
	return l
}

// specScenario compares band levels of a run with the reference.
type specScenario struct {
	name  string
	log   *refLog
	total uint64
	from  int
	ref   [2][]float64 // band levels in dB per model
	w     float64
}

const (
	specN    = 16384
	specLo   = 100.0
	specHi   = 14000.0
	specBPO  = 3
	specSkip = 40000 // warm-up cycles before the analysis window
)

func newSpec(name string, l *refLog) *specScenario {
	return &specScenario{name: name, log: l, total: uint64(specSkip + 5*specN), from: specSkip, w: 1}
}

func (s *specScenario) bands(x []float64) []float64 {
	_, db := bandLevels(welch(x, s.from, int(s.total), specN), specN, clockPAL, specLo, specHi, specBPO)
	return db
}

func loadSpecs(t *testing.T, list []*specScenario) {
	for _, s := range list {
		for _, m := range []Model{Model6581, Model8580} {
			s.ref[m] = s.bands(refRun(t, m, true, s.log, s.total))
		}
	}
}

// specErr is the mean square dB difference over the bands.
func (s *specScenario) specErr(m Model, mx Mixer) float64 {
	d := s.bands(ourRun(m, mx, s.log, s.total))
	var e float64
	for i := range d {
		x := d[i] - s.ref[m][i]
		e += x * x
	}
	return e / float64(len(d))
}

// fitSpec adjusts parameters to minimise the dB error of the scenarios.
func fitSpec(t *testing.T, m Model, base analogParams, list []*specScenario, set func(*analogParams) []fitParam, iters int) analogParams {
	q := base
	ps := set(&q)
	x := make([]float64, len(ps))
	st := make([]float64, len(ps))
	for i, p := range ps {
		x[i], st[i] = *p.ptr, p.step
	}
	apply := func(v []float64) analogParams {
		q := base
		qs := set(&q)
		for i := range qs {
			*qs[i].ptr = v[i]
		}
		return q
	}
	f := func(v []float64) float64 {
		mx := NewAnalogMixer(m)
		mx.setParams(apply(v))
		var e float64
		for _, s := range list {
			mx.reset()
			e += s.w * s.specErr(m, mx)
		}
		return math.Sqrt(e / float64(len(list)))
	}
	before := f(x)
	best := nelderMead(x, st, f, iters)
	t.Logf("%v spectral fit: rms dB %.2f -> %.2f", m, before, best)
	for i, p := range ps {
		t.Logf("  %s = %.6g", p.name, x[i])
	}
	return apply(x)
}

// TestFitBoard fits the board filter on the step of a volume change: the
// first 150 cycles after the step give the low pass, the long tail the DC
// block.
func TestFitBoard(t *testing.T) {
	fitEnabled(t)
	l := &refLog{}
	l.w(0, 24, 0)
	l.w(0, 5, 0)
	l.w(0, 6, 0xf0)
	l.w(0, 4, 0x41)
	l.w(20000, 24, 15)
	lp := &scenario{name: "lp", log: l, total: 300000, from: 19995, to: 20150, w: 1}
	hp := &scenario{name: "hp", log: l, total: 300000, from: 22000, w: 1}
	loadScenarios(t, true, []*scenario{lp, hp})
	for _, m := range []Model{Model6581, Model8580} {
		runFit(t, m, []*scenario{lp}, func(p *analogParams) []fitParam {
			return []fitParam{{"extLP", &p.extLP, 1e-6}, {"vWave", &p.vWave, 0.01}}
		}, 200)
		runFit(t, m, []*scenario{hp}, func(p *analogParams) []fitParam {
			return []fitParam{{"extHP", &p.extHP, 0.01}, {"vWave", &p.vWave, 0.01}, {"outDC", &p.outDC, 0.01}}
		}, 200)
	}
}
