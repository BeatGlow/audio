package sid

import "testing"

const palClock = 985248

// allVoices sets three voices with different waveforms, fast envelopes and
// moderate frequencies.
func allVoices(c *Chip) {
	cfg := []struct {
		f    uint16
		ctrl byte
		ad   byte
		sr   byte
	}{
		{0x1cd6, 0x41, 0x25, 0xa6},
		{0x0e6b, 0x21, 0x48, 0x88},
		{0x2a3c, 0x11, 0x00, 0xf9},
	}
	for v, x := range cfg {
		setFreq(c, v, x.f, 0)
		c.Write(reg(v, rPwHi), 0x08, 0)
		c.Write(reg(v, rAD), x.ad, 0)
		c.Write(reg(v, rSR), x.sr, 0)
		c.Write(reg(v, rCtrl), x.ctrl, 0)
	}
}

// BenchmarkClockSecondAllVoices clocks one PAL second with all voices
// active, with a gate toggle every 20 ms so the envelopes keep moving.
func BenchmarkClockSecondAllVoices(b *testing.B) {
	c := New(Model6581)
	allVoices(c)
	var cycle uint64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for k := 0; k < 50; k++ {
			cycle += palClock / 50
			c.Write(reg(k%3, rCtrl), byte(0x41&^uint(k&1)), cycle)
		}
	}
}

// BenchmarkClockSecondNoiseSync clocks one PAL second with noise, hard sync
// and ring modulation.
func BenchmarkClockSecondNoiseSync(b *testing.B) {
	c := New(Model6581)
	setFreq(c, 0, 0x2a3c, 0)
	setFreq(c, 1, 0x1cd6, 0)
	setFreq(c, 2, 0x0e6b, 0)
	c.Write(reg(0, rCtrl), 0x83, 0) // noise, sync
	c.Write(reg(1, rCtrl), 0x17, 0) // triangle, sync, ring
	c.Write(reg(2, rCtrl), 0x23, 0) // sawtooth, sync
	for v := 0; v < 3; v++ {
		c.Write(reg(v, rAD), 0x08, 0)
		c.Write(reg(v, rSR), 0xf8, 0)
	}
	var cycle uint64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cycle += palClock
		c.ClockTo(cycle)
	}
}

// BenchmarkOutputSecond renders one PAL second of per-cycle mixer samples
// with the [LinearMixer]. The analog mixer is measured by
// BenchmarkAnalogSecond.
func BenchmarkOutputSecond(b *testing.B) {
	c := New(Model6581)
	c.SetMixer(LinearMixer{})
	allVoices(c)
	c.Write(regModeVol, 0x0f, 0)
	buf := make([]int32, palClock)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Output(buf)
	}
}

// BenchmarkOutputSecondNoiseSync renders one PAL second of samples with
// noise, hard sync and ring modulation.
func BenchmarkOutputSecondNoiseSync(b *testing.B) {
	c := New(Model6581)
	c.SetMixer(LinearMixer{})
	setFreq(c, 0, 0x2a3c, 0)
	setFreq(c, 1, 0x1cd6, 0)
	setFreq(c, 2, 0x0e6b, 0)
	c.Write(reg(0, rCtrl), 0x83, 0) // noise, sync
	c.Write(reg(1, rCtrl), 0x17, 0) // triangle, sync, ring
	c.Write(reg(2, rCtrl), 0x23, 0) // sawtooth, sync
	for v := 0; v < 3; v++ {
		c.Write(reg(v, rAD), 0x08, 0)
		c.Write(reg(v, rSR), 0xf8, 0)
	}
	c.Write(regModeVol, 0x0f, 0)
	buf := make([]int32, palClock)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Output(buf)
	}
}

// combinedBench renders one PAL second with combined triangle and pulse
// waveforms, triangle and sawtooth, plus one noise voice mixed with pulse
// (the per-cycle write-back path), through the given combiner and the
// linear mixer.
func combinedBench(b *testing.B, m Model, comb Combiner) {
	c := New(m)
	c.SetCombiner(comb)
	c.SetMixer(LinearMixer{})
	setFreq(c, 0, 0x1cd6, 0)
	setFreq(c, 1, 0x0e6b, 0)
	setFreq(c, 2, 0x2a3c, 0)
	c.Write(reg(0, rCtrl), 0x61, 0) // triangle, pulse
	c.Write(reg(1, rCtrl), 0x31, 0) // triangle, sawtooth
	c.Write(reg(2, rCtrl), 0xa1, 0) // pulse, noise
	for v := 0; v < 3; v++ {
		c.Write(reg(v, rPwHi), 0x08, 0)
		c.Write(reg(v, rAD), 0x08, 0)
		c.Write(reg(v, rSR), 0xf8, 0)
	}
	c.Write(regModeVol, 0x0f, 0)
	buf := make([]int32, palClock)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Output(buf)
	}
}

// BenchmarkOutputSecondCombined is the default combiner on the 8580.
func BenchmarkOutputSecondCombined(b *testing.B) { combinedBench(b, Model8580, nil) }

// BenchmarkOutputSecondCombinedAND is the AND path, the previous default.
func BenchmarkOutputSecondCombinedAND(b *testing.B) { combinedBench(b, Model8580, CombineAND) }

// BenchmarkOutputSecondCombined6581 is the default combiner on the 6581,
// where sawtooth with triangle takes the per-cycle MSB write-back.
func BenchmarkOutputSecondCombined6581(b *testing.B) { combinedBench(b, Model6581, nil) }

// BenchmarkOutputSecondCombined6581AND is the AND path on the 6581.
func BenchmarkOutputSecondCombined6581AND(b *testing.B) {
	combinedBench(b, Model6581, CombineAND)
}

// heldBench renders one PAL second after all three voices drop their
// waveform selection, so the held output is generated until it has decayed.
func heldBench(b *testing.B, m Model) {
	c := New(m)
	c.SetMixer(LinearMixer{})
	setFreq(c, 0, 0x1cd6, 0)
	setFreq(c, 1, 0x0e6b, 0)
	setFreq(c, 2, 0x2a3c, 0)
	for v := 0; v < 3; v++ {
		c.Write(reg(v, rAD), 0x08, 0)
		c.Write(reg(v, rSR), 0xf8, 0)
	}
	c.Write(regModeVol, 0x0f, 0)
	buf := make([]int32, palClock)
	small := buf[:1000]
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for v := 0; v < 3; v++ {
			c.Write(reg(v, rCtrl), 0x21, c.Cycle())
		}
		c.Output(small)
		for v := 0; v < 3; v++ {
			c.Write(reg(v, rCtrl), 0x01, c.Cycle())
		}
		c.Output(buf)
	}
}

// BenchmarkOutputSecondHeld6581 and BenchmarkOutputSecondHeld8580 measure the
// held waveform output after the waveform selection is cleared.
func BenchmarkOutputSecondHeld6581(b *testing.B) { heldBench(b, Model6581) }
func BenchmarkOutputSecondHeld8580(b *testing.B) { heldBench(b, Model8580) }
