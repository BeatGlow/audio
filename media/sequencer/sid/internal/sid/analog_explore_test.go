package sid

import (
	"fmt"
	"math"
	"testing"
)

func cutoffSpecs(res int, fcs []int) []*specScenario {
	var out []*specScenario
	for _, fc := range fcs {
		for _, mode := range []int{1, 2, 4} {
			out = append(out, newSpec(fmt.Sprintf("m%d fc%03x r%d", mode, fc, res), sweepLog(0x81, 0xffff, 1, mode, fc, res, 15, 15)))
		}
	}
	return out
}

func TestFitCutoff(t *testing.T) {
	fitEnabled(t)
	list := cutoffSpecs(0, []int{0x040, 0x100, 0x200, 0x400, 0x600, 0x7ff})
	loadSpecs(t, list)
	for _, m := range []Model{Model6581, Model8580} {
		p := fitSpec(t, m, analogDefaults[m], list, func(p *analogParams) []fitParam {
			ps := []fitParam{{"fMin", &p.fMin, 20}, {"fSlope", &p.fSlope, 1000}}
			if m == Model6581 {
				ps = append(ps, fitParam{"fX0", &p.fX0, 0.02}, fitParam{"fD", &p.fD, 0.005})
			}
			return append(ps,
				fitParam{"tapLP", &p.tapLP, 0.05}, fitParam{"tapBP", &p.tapBP, 0.05}, fitParam{"tapHP", &p.tapHP, 0.05},
				fitParam{"hpFloor", &p.hpFloor, 0.01}, fitParam{"bpFloor", &p.bpFloor, 0.01}, fitParam{"rq0", &p.rq0, 0.05})
		}, 400)
		_ = p
	}
}

// TestDiffTable prints model minus reference band levels per mode, fc, res.
func TestDiffTable(t *testing.T) {
	fitEnabled(t)
	var list []*specScenario
	for _, res := range []int{0, 8, 15} {
		list = append(list, cutoffSpecs(res, []int{0x040, 0x200, 0x400, 0x600, 0x7ff})...)
	}
	loadSpecs(t, list)
	for _, m := range []Model{Model6581, Model8580} {
		var tot float64
		for _, s := range list {
			mx := NewAnalogMixer(m)
			d := s.bands(ourRun(m, mx, s.log, s.total))
			line := fmt.Sprintf("%v %-14s", m, s.name)
			var e float64
			for i := range d {
				line += fmt.Sprintf(" %+3.0f", d[i]-s.ref[m][i])
				e += (d[i] - s.ref[m][i]) * (d[i] - s.ref[m][i])
			}
			tot += e / float64(len(d))
			t.Log(line)
		}
		t.Logf("%v rms %.2f dB", m, math.Sqrt(tot/float64(len(list))))
	}
}

// TestCurvePoints finds the filter frequency that fits best at single FC
// codes (others parameters fixed), to see the shape of the cutoff curve.
func TestCurvePoints(t *testing.T) {
	fitEnabled(t)
	fcs := []int{0x000, 0x020, 0x050, 0x080, 0x0c0, 0x100, 0x180, 0x200, 0x280, 0x300, 0x380, 0x400, 0x480, 0x500, 0x580, 0x600, 0x680, 0x700, 0x7ff}
	for _, m := range []Model{Model6581, Model8580} {
		for _, fc := range fcs {
			list := cutoffSpecs(0, []int{fc})
			loadSpecs(t, list)
			f := func(lf float64) float64 {
				p := analogDefaults[m]
				p.fMin, p.fSlope = math.Exp(lf), 0
				mx := NewAnalogMixer(m)
				mx.setParams(p)
				var e float64
				for _, s := range list {
					mx.reset()
					e += s.specErr(m, mx)
				}
				return math.Sqrt(e / float64(len(list)))
			}
			lo, hi := math.Log(30.0), math.Log(20000.0)
			for i := 0; i < 24; i++ {
				a := lo + (hi-lo)*0.382
				b := lo + (hi-lo)*0.618
				if f(a) < f(b) {
					hi = b
				} else {
					lo = a
				}
			}
			lf := (lo + hi) / 2
			mf := NewAnalogMixer(m).cutoffHz(uint16(fc))
			t.Logf("%v fc %03x ref-fit f0 %.0f Hz model %.0f Hz err %+.1f%% rms %.2f dB", m, fc, math.Exp(lf), mf, 100*(mf/math.Exp(lf)-1), f(lf))
		}
	}
}

// polishSpecs is the scenario set of the final spectral fit: unfiltered
// noise for the voice level, and the three modes at several cutoffs and
// resonances.
func polishSpecs() []*specScenario {
	list := []*specScenario{newSpec("direct", sweepLog(0x81, 0xffff, 0, 0, 0x400, 0, 15, 15))}
	for _, res := range []int{0, 8, 15} {
		list = append(list, cutoffSpecs(res, []int{0x040, 0x200, 0x500, 0x7ff})...)
	}
	return list
}

func TestFitPolish(t *testing.T) {
	fitEnabled(t)
	list := polishSpecs()
	loadSpecs(t, list)
	for _, m := range []Model{Model6581, Model8580} {
		fitSpec(t, m, analogDefaults[m], list, func(p *analogParams) []fitParam {
			ps := []fitParam{{"vWave", &p.vWave, 0.01}, {"fMin", &p.fMin, 20}, {"fSlope", &p.fSlope, 1000}}
			if m == Model6581 {
				ps = append(ps, fitParam{"fX0", &p.fX0, 0.02}, fitParam{"fD", &p.fD, 0.005})
			}
			return append(ps,
				fitParam{"tapLP", &p.tapLP, 0.05}, fitParam{"tapBP", &p.tapBP, 0.05}, fitParam{"tapHP", &p.tapHP, 0.05},
				fitParam{"hpFloor", &p.hpFloor, 0.01}, fitParam{"bpFloor", &p.bpFloor, 0.01},
				fitParam{"rq0", &p.rq0, 0.05}, fitParam{"rqK", &p.rqK, 0.01})
		}, 700)
	}
}

// TestResPeak compares the height of the band-pass resonance peak (level
// at the peak above the level one decade below the cutoff) with the reference.
func TestResPeak(t *testing.T) {
	fitEnabled(t)
	for _, m := range []Model{Model6581, Model8580} {
		for _, fc := range []int{0x200, 0x500} {
			for _, res := range []int{0, 4, 8, 12, 15} {
				s := newSpec("", sweepLog(0x81, 0xffff, 1, 2, fc, res, 15, 15))
				const n = specN
				pr := welch(refRun(t, m, true, s.log, s.total), s.from, int(s.total), n)
				po := welch(ourRun(m, NewAnalogMixer(m), s.log, s.total), s.from, int(s.total), n)
				_, dr := bandLevels(pr, n, clockPAL, 150, 14000, 6)
				_, do := bandLevels(po, n, clockPAL, 150, 14000, 6)
				peak := func(d []float64) float64 {
					mx := d[0]
					for _, v := range d {
						mx = math.Max(mx, v)
					}
					return mx - d[0]
				}
				t.Logf("%v fc %03x res %2d: BP peak ref %.1f dB model %.1f dB err %+.1f dB", m, fc, res, peak(dr), peak(do), peak(do)-peak(dr))
			}
		}
	}
}

// TestFitCurve fits the cutoff curve alone at resonance 0 over the FC range,
// with the other parameters fixed.
func TestFitCurve(t *testing.T) {
	fitEnabled(t)
	list := cutoffSpecs(0, []int{0x020, 0x080, 0x100, 0x180, 0x200, 0x300, 0x400, 0x500, 0x600, 0x7ff})
	loadSpecs(t, list)
	for _, m := range []Model{Model6581, Model8580} {
		fitSpec(t, m, analogDefaults[m], list, func(p *analogParams) []fitParam {
			ps := []fitParam{{"fMin", &p.fMin, 20}, {"fSlope", &p.fSlope, 1000}}
			if m == Model6581 {
				ps = append(ps, fitParam{"fX0", &p.fX0, 0.02}, fitParam{"fD", &p.fD, 0.005})
			}
			return ps
		}, 250)
	}
}

// TestFitTaps fits the taps, floors and resonance with the cutoff curve fixed.
func TestFitTaps(t *testing.T) {
	fitEnabled(t)
	list := polishSpecs()
	loadSpecs(t, list)
	for _, m := range []Model{Model6581, Model8580} {
		fitSpec(t, m, analogDefaults[m], list, func(p *analogParams) []fitParam {
			return []fitParam{{"vWave", &p.vWave, 0.01},
				{"tapLP", &p.tapLP, 0.05}, {"tapBP", &p.tapBP, 0.05}, {"tapHP", &p.tapHP, 0.05},
				{"hpFloor", &p.hpFloor, 0.01}, {"bpFloor", &p.bpFloor, 0.01},
				{"rq0", &p.rq0, 0.05}, {"rqK", &p.rqK, 0.01}}
		}, 350)
	}
}
