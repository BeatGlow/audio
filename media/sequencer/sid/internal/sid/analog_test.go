package sid

import (
	"math"
	"testing"
)

// blockOf builds a block of n cycles where voice 1 plays a square wave with
// the given period in cycles at full envelope. Other voices are silent.
func blockOf(m Model, n, period int, level uint16) (*Block, *[3][blockLen]uint16, *[3][blockLen]uint8) {
	var w [3][blockLen]uint16
	var e [3][blockLen]uint8
	b := &Block{Model: m, Volume: 15}
	for v := 0; v < 3; v++ {
		b.Wave[v], b.Env[v] = w[v][:n], e[v][:n]
	}
	for i := 0; i < n; i++ {
		if period > 0 && (i/(period/2))%2 == 0 {
			w[0][i] = level
		}
		e[0][i] = 255
	}
	return b, &w, &e
}

// squareLevel plays the block repeatedly through the mixer and returns the
// RMS of the output after removing the mean and the slope. The board's DC
// blocker drifts slowly, which would otherwise count as signal. The block
// holds a whole number of periods, so repeating it is continuous.
func squareLevel(a *AnalogMixer, b *Block) float64 {
	const blocks = 40
	out := make([]int32, len(b.Wave[0]))
	var y []float64
	for k := 0; k < blocks; k++ {
		a.MixBlock(b, out)
		if k < blocks/2 {
			continue
		}
		for _, s := range out {
			y = append(y, float64(s))
		}
	}
	n := float64(len(y))
	var sx, sy, sxx, sxy float64
	for i, v := range y {
		x := float64(i)
		sx, sy, sxx, sxy = sx+x, sy+v, sxx+x*x, sxy+x*v
	}
	slope := (n*sxy - sx*sy) / (n*sxx - sx*sx)
	icpt := (sy - slope*sx) / n
	var sq float64
	for i, v := range y {
		r := v - icpt - slope*float64(i)
		sq += r * r
	}
	return math.Sqrt(sq / n)
}

func TestAnalogFilterModes(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		run := func(mode, route uint8, fc uint16, period int) float64 {
			b, _, _ := blockOf(m, blockLen, period, 0xfff)
			b.Cutoff, b.Mode, b.Route = fc, mode, route
			return squareLevel(NewAnalogMixer(m), b)
		}
		// Low pass: a low cutoff takes the 7.7 kHz square down a lot compared
		// with a high cutoff.
		lpLow, lpHigh := run(ModeLowPass, RouteVoice1, 0x040, 128), run(ModeLowPass, RouteVoice1, 0x700, 128)
		if lpLow > lpHigh/8 {
			t.Errorf("%v LP at 7.7 kHz: %.1f at a low cutoff, %.1f at a high one, want 18 dB apart", m, lpLow, lpHigh)
		}
		// High pass: the 1.9 kHz square passes a low cutoff and is cut by a high one.
		hpLow, hpHigh := run(ModeHighPass, RouteVoice1, 0x040, 512), run(ModeHighPass, RouteVoice1, 0x600, 512)
		if hpHigh > hpLow/4 {
			t.Errorf("%v HP at 1.9 kHz: %.1f at a low cutoff, %.1f at a high one, want 12 dB apart", m, hpLow, hpHigh)
		}
		// A voice routed into the filter with no mode selected is not heard
		// (apart from a small leak). Unrouted it is heard in full.
		off := run(0, RouteVoice1, 0x400, 128)
		direct := run(0, 0, 0x400, 128)
		if direct < 100 || off > direct/10 {
			t.Errorf("%v: routed without mode %.1f, unrouted %.1f", m, off, direct)
		}
	}
}

func TestAnalogCutoffRises(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		a := NewAnalogMixer(m)
		prev := 0.0
		for fc := uint16(0); fc < 2048; fc += 64 {
			f := a.cutoffHz(fc)
			if f <= prev {
				t.Fatalf("%v: cutoff %d Hz at fc %d does not rise above %.1f", m, int(f), fc, prev)
			}
			prev = f
		}
		if lo, hi := a.cutoffHz(0), a.cutoffHz(2047); lo < 1 || lo > 400 || hi < 8000 || hi > 30000 {
			t.Errorf("%v: cutoff range %.0f..%.0f Hz", m, lo, hi)
		}
	}
}

// TestAnalogBlockSplit checks that the state carries across blocks: one
// long run gives the same samples as the same cycles in short blocks.
func TestAnalogBlockSplit(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		b, w, e := blockOf(m, blockLen, 200, 0xc00)
		for i := range w[1] {
			w[1][i], e[1][i] = uint16(i*37)&0xfff, 200
		}
		b.Mode, b.Route, b.Cutoff, b.Resonance = ModeBandPass|ModeLowPass, RouteVoice1|RouteVoice2, 0x300, 9
		whole := NewAnalogMixer(m)
		split := NewAnalogMixer(m)
		want := make([]int32, blockLen)
		whole.MixBlock(b, want)
		got := make([]int32, blockLen)
		const k = 100
		for from := 0; from < blockLen; from += k {
			to := min(from+k, blockLen)
			sb := *b
			for v := 0; v < 3; v++ {
				sb.Wave[v], sb.Env[v] = b.Wave[v][from:to], b.Env[v][from:to]
			}
			split.MixBlock(&sb, got[from:to])
		}
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("%v: sample %d is %d split, %d whole", m, i, got[i], want[i])
			}
		}
	}
}

func TestAnalogVoice3Off(t *testing.T) {
	a := NewAnalogMixer(Model8580)
	mk := func(mode, route uint8) float64 {
		a.reset()
		b, w, e := blockOf(Model8580, blockLen, 0, 0)
		for i := range w[2] {
			w[2][i], e[2][i] = 0xfff, 255
		}
		b.Mode, b.Route, b.Cutoff = mode, route, 0x7ff
		out := make([]int32, blockLen)
		for k := 0; k < 4; k++ {
			a.MixBlock(b, out)
		}
		return float64(out[blockLen-1])
	}
	on := mk(0, 0)
	off := mk(ModeVoice3Off, 0)
	routed := mk(ModeVoice3Off|ModeLowPass, RouteVoice3)
	if math.Abs(on-off) < 1000 {
		t.Errorf("3 OFF changes output by %.0f only", on-off)
	}
	if math.Abs(routed-off) < 1000 {
		t.Errorf("routed voice 3 is not heard with 3 OFF: %.0f vs %.0f", routed, off)
	}
}

// TestAnalogVolumeScales checks that volume multiplies the voice signal and
// that volume 0 leaves only the DC path of the volume stage, which the high
// pass of the board removes again.
func TestAnalogVolumeScales(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		amp := func(vol uint8) float64 {
			b, _, _ := blockOf(m, blockLen, 128, 0xfff)
			b.Volume = vol
			return squareLevel(NewAnalogMixer(m), b)
		}
		a15, a8, a0 := amp(15), amp(8), amp(0)
		if r := a8 / a15; math.Abs(r-8.0/15) > 0.02 {
			t.Errorf("%v: volume 8 gives %.3f of volume 15, want %.3f", m, r, 8.0/15)
		}
		if a0 > a15/1000 {
			t.Errorf("%v: volume 0 still gives %.2f (volume 15: %.2f)", m, a0, a15)
		}
	}
}

// TestAnalogNoClip drives all voices at full level through all taps at the
// loudest settings and checks that the output stays inside 16 bits.
func TestAnalogNoClip(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		a := NewAnalogMixer(m)
		b, w, e := blockOf(m, blockLen, 0, 0)
		b.Mode, b.Route, b.Cutoff, b.Resonance = ModeLowPass|ModeBandPass|ModeHighPass, RouteVoice1|RouteVoice2, 0x500, 15
		var peak int32
		out := make([]int32, blockLen)
		for k := 0; k < 200; k++ {
			for i := 0; i < blockLen; i++ {
				for v := 0; v < 3; v++ {
					w[v][i], e[v][i] = uint16((i*(v+3)*977+k*131)&0xfff), 255
				}
			}
			a.MixBlock(b, out)
			for _, s := range out {
				peak = max(peak, s, -s)
			}
		}
		if peak >= 32768 {
			t.Errorf("%v: peak %d, want within 16 bits", m, peak)
		}
		if peak < 1000 {
			t.Errorf("%v: peak %d, output is nearly silent", m, peak)
		}
	}
}

// TestAnalogClock checks that the cutoff is fixed in Hz: at the NTSC clock
// the per-cycle coefficient shrinks with the clock ratio.
func TestAnalogClock(t *testing.T) {
	a := NewAnalogMixer(Model8580)
	b := NewAnalogMixer(Model8580)
	b.SetClock(clockNTSC)
	blk, _, _ := blockOf(Model8580, blockLen, 0, 0)
	blk.Cutoff = 0x400
	out := make([]int32, blockLen)
	a.MixBlock(blk, out)
	b.MixBlock(blk, out)
	if r := a.w / b.w; math.Abs(r-float64(clockNTSC)/clockPAL) > 1e-9 {
		t.Errorf("coefficient ratio %.6f, want %.6f", r, float64(clockNTSC)/clockPAL)
	}
}

// TestAnalogResonance checks that the top resonance setting raises the
// band-pass level at the cutoff above the lowest setting.
func TestAnalogResonance(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		a := NewAnalogMixer(m)
		const period = 128 // 7.7 kHz
		fc := uint16(0)
		for a.cutoffHz(fc) < clockPAL/period && fc < 2047 {
			fc++
		}
		at := func(res uint8) float64 {
			b, _, _ := blockOf(m, blockLen, period, 0xfff)
			b.Mode, b.Route, b.Cutoff, b.Resonance = ModeBandPass, RouteVoice1, fc, res
			return squareLevel(NewAnalogMixer(m), b)
		}
		if lo, hi := at(0), at(15); hi < lo*1.3 {
			t.Errorf("%v: BP level at cutoff %.1f (res 0), %.1f (res 15), want a clear rise", m, lo, hi)
		}
	}
}

func BenchmarkAnalogMixBlock(b *testing.B) {
	for _, m := range []Model{Model6581, Model8580} {
		b.Run(m.String(), func(b *testing.B) {
			a := NewAnalogMixer(m)
			blk, w, e := blockOf(m, blockLen, 200, 0xc00)
			for v := 0; v < 3; v++ {
				for i := 0; i < blockLen; i++ {
					w[v][i], e[v][i] = uint16(i*(v+1)*53)&0xfff, 200
				}
			}
			blk.Mode, blk.Route, blk.Cutoff, blk.Resonance = ModeLowPass|ModeHighPass, RouteVoice1|RouteVoice3, 0x300, 7
			out := make([]int32, blockLen)
			b.SetBytes(blockLen)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				a.MixBlock(blk, out)
			}
		})
	}
}

// BenchmarkAnalogSecond renders one PAL second of chip output through the
// analog mixer, with the filter in use.
func BenchmarkAnalogSecond(b *testing.B) {
	for _, m := range []Model{Model6581, Model8580} {
		for _, filt := range []bool{false, true} {
			name := m.String() + "/direct"
			if filt {
				name = m.String() + "/filter"
			}
			b.Run(name, func(b *testing.B) {
				c := New(m)
				allVoices(c)
				c.Write(regModeVol, 0x1f, 0)
				if filt {
					c.Write(regModeVol, 0x5f, 0)
					c.Write(regFilterHi, 0x60, 0)
					c.Write(regResRoute, 0x87, 0)
				}
				buf := make([]int32, palClock)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					c.Output(buf)
				}
			})
		}
	}
}
