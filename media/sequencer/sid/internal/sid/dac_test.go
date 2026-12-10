package sid

import (
	"math"
	"testing"
)

// A 2-bit ladder with leg ratio 3 and no terminator, solved by hand: with
// R = 1 the nodal equations are (4/3) v0 - v1 = b0/3 and (4/3) v1 - v0 =
// b1/3, which give the weights 3/7 for bit 0 and 4/7 for bit 1.
func TestLadderHandComputed(t *testing.T) {
	l := ladder{bits: 2, leg: 3}
	w := l.weights()
	if math.Abs(w[0]-3.0/7) > 1e-12 || math.Abs(w[1]-4.0/7) > 1e-12 {
		t.Fatalf("weights = %v, want [3/7 4/7]", w)
	}
	var tab [4]float32
	l.table(tab[:])
	want := [4]float32{0, 3.0 / 7, 4.0 / 7, 1}
	for c := range tab {
		if math.Abs(float64(tab[c]-want[c])) > 1e-6 {
			t.Errorf("table[%d] = %v, want %v", c, tab[c], want[c])
		}
	}
}

// An ideal ladder (leg 2R, terminator 2R) weighs each bit twice the one
// below it, so the table is exactly linear.
func TestLadderIdealIsLinear(t *testing.T) {
	l := ladder{bits: 5, leg: 2, term: 2}
	tab := make([]float32, 32)
	l.table(tab)
	for c, v := range tab {
		if math.Abs(float64(v)-float64(c)/31) > 1e-6 {
			t.Errorf("table[%d] = %v, want %v", c, v, float64(c)/31)
		}
	}
	// Unit step of 1/4 per code for 2 bits before normalisation: bit 1
	// weighs 2/3 of the sum, bit 0 weighs 1/3.
	w := ladder{bits: 2, leg: 2, term: 2}.weights()
	if math.Abs(w[1]/w[0]-2) > 1e-12 {
		t.Errorf("w1/w0 = %v, want 2", w[1]/w[0])
	}
}

func TestDACEndpoints(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		w, e, c := waveDAC(m), envDAC(m), cutoffDAC(m)
		if w[0] != 0 || w[4095] != 1 {
			t.Errorf("%v wave endpoints %v, %v", m, w[0], w[4095])
		}
		if e[0] != 0 || e[255] != 1 {
			t.Errorf("%v env endpoints %v, %v", m, e[0], e[255])
		}
		// FC 0x7FF drives DAC bits 11 to 1 on the 8580 and bits 11 to 0 on
		// the 6581, whose bit 11 is the tied one.
		if c[2047] < 0.9995 {
			t.Errorf("%v cutoff top %v", m, c[2047])
		}
	}
	// The 6581 cutoff DAC has its top bit tied high, so FC 0 sits near half
	// scale. The 8580 starts near zero (the forced LSB only).
	if c := cutoffDAC(Model6581)[0]; c < 0.45 || c > 0.55 {
		t.Errorf("6581 cutoff[0] = %v, want about 0.5", c)
	}
	if c := cutoffDAC(Model8580)[0]; c <= 0 || c > 1.0/2048 {
		t.Errorf("8580 cutoff[0] = %v, want the forced LSB only", c)
	}
}

func TestDACSharedTables(t *testing.T) {
	first := waveDAC(Model6581)
	if again := waveDAC(Model6581); first != again || first == waveDAC(Model8580) {
		t.Error("tables must be computed once per model")
	}
}

func steps[T float32](tab []T) (down int, first int) {
	first = -1
	for c := 1; c < len(tab); c++ {
		if tab[c] < tab[c-1] {
			if first < 0 {
				first = c
			}
			down++
		}
	}
	return down, first
}

// The 8580 ladders are close to ideal: monotonic, and within 0.05 percent of
// full scale of a straight line.
func TestDAC8580NearLinear(t *testing.T) {
	const bound = 0.0005
	check := func(name string, tab []float32, lo, hi float64) {
		t.Helper()
		if down, at := steps(tab); down != 0 {
			t.Errorf("%s not monotonic at %d", name, at)
		}
		var worst float64
		for c, v := range tab {
			want := lo + (hi-lo)*float64(c)/float64(len(tab)-1)
			worst = math.Max(worst, math.Abs(float64(v)-want))
		}
		if worst > bound {
			t.Errorf("%s deviates %.5f from a straight line, bound %v", name, worst, bound)
		}
	}
	check("wave", waveDAC(Model8580)[:], 0, 1)
	check("env", envDAC(Model8580)[:], 0, 1)
	c := cutoffDAC(Model8580)
	check("cutoff", c[1:], float64(c[1]), 1)
}

// With a leg ratio above 2 and no terminator each bit weighs less than twice
// the one below it, so the 6581 steps down at the major carries, and the
// error is much larger than on the 8580.
func TestDAC6581Nonlinear(t *testing.T) {
	w := waveDAC(Model6581)
	if down, first := steps(w[:]); down == 0 || first != 0x8 {
		t.Errorf("wave: %d down steps, first at %#x, want the first drop at the carry into bit 3", down, first)
	}
	if w[0x800] >= w[0x7FF] {
		t.Errorf("wave[0x800] %v should be below wave[0x7FF] %v", w[0x800], w[0x7FF])
	}
	e := envDAC(Model6581)
	if down, first := steps(e[:]); down == 0 || first != 0x8 {
		t.Errorf("env: %d down steps, first at %#x, want the first drop at the carry into bit 3", down, first)
	}
	if e[0x80] >= e[0x7F] {
		t.Errorf("env[0x80] %v should be below env[0x7F] %v", e[0x80], e[0x7F])
	}
	var worst float64
	for c, v := range w {
		worst = math.Max(worst, math.Abs(float64(v)-float64(c)/4095))
	}
	if worst < 0.01 {
		t.Errorf("6581 wave max deviation %.5f, want a visible nonlinearity", worst)
	}
	// The 6581 cutoff ladder has a leg ratio below 2, which makes every bit
	// heavier than the sum of the lower ones: monotonic.
	if down, at := steps(cutoffDAC(Model6581)[:]); down != 0 {
		t.Errorf("6581 cutoff not monotonic at %d", at)
	}
}

func TestVolumeDC(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		if v := volumeDC(m, 0); v != 0 {
			t.Errorf("%v volumeDC(0) = %v, want 0", m, v)
		}
		if volumeDC(m, 0x1F) != volumeDC(m, 0x0F) {
			t.Errorf("%v volumeDC must use the low 4 bits only", m)
		}
	}
	// The 6581 gives a positive, rising and compressing DC (digi is loud).
	prev := volumeDC(Model6581, 0)
	prevStep := float32(math.Inf(1))
	for v := uint8(1); v < 16; v++ {
		d := volumeDC(Model6581, v)
		step := d - prev
		if step <= 0 || step >= prevStep {
			t.Errorf("6581 step %d = %v after %v, want positive and shrinking", v, step, prevStep)
		}
		prev, prevStep = d, step
	}
	// The 8580 DC is much smaller, falls with the volume and is linear to
	// within 2 percent.
	d15 := volumeDC(Model8580, 15)
	if d15 >= 0 || math.Abs(float64(d15)) >= float64(volumeDC(Model6581, 15))/3 {
		t.Errorf("8580 volumeDC(15) = %v, want negative and well below the 6581 %v", d15, volumeDC(Model6581, 15))
	}
	for v := uint8(1); v < 16; v++ {
		want := d15 * float32(v) / 15
		if math.Abs(float64(volumeDC(Model8580, v)-want)) > 0.02*math.Abs(float64(d15)) {
			t.Errorf("8580 volumeDC(%d) = %v, want about %v", v, volumeDC(Model8580, v), want)
		}
	}
}

func BenchmarkDACBuild(b *testing.B) {
	for _, m := range []Model{Model6581, Model8580} {
		b.Run(m.String(), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var t dacTables
				t.build(m)
			}
		})
	}
}
