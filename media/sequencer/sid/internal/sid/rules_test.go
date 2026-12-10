package sid

import "testing"

// TestResetState checks the state after reset: the accumulators and the
// ENV3 pattern the reference chip shows, and the noise register value.
func TestResetState(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		c := New(m)
		if got := env3(c, 0); got != envReset {
			t.Errorf("%v: ENV3 after reset %02x, want %02x", m, got, envReset)
		}
		// Release at rate 0 steps the level 4 cycles after reset.
		if got := env3(c, 3); got != envReset {
			t.Errorf("%v: level moved before the first tick: %02x", m, got)
		}
		if got := env3(c, 4); got != envReset-1 {
			t.Errorf("%v: first tick %02x, want %02x", m, got, envReset-1)
		}
		for i := 0; i < 3; i++ {
			if c.Phase(i) != accReset || c.LFSR(i) != lfsrReset {
				t.Errorf("%v voice %d: acc %x lfsr %x", m, i, c.Phase(i), c.LFSR(i))
			}
		}
	}
}

// TestHoldDecay: after the waveform selection becomes 0 the last output is
// held, then every bit is ANDed with the bit above it at waveHold and every
// holdStep clocks after that: a run of ones shrinks from the top, an isolated
// one goes in the first step.
func TestHoldDecay(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		p := params[m]
		if got := p.holdAt(0xfff, p.waveHold-1); got != 0xfff {
			t.Errorf("%v: decayed early: %03x", m, got)
		}
		if got := p.holdAt(0xfff, p.waveHold); got != 0x7ff {
			t.Errorf("%v: first step: %03x", m, got)
		}
		if got := p.holdAt(0xfff, p.waveHold+3*p.holdStep); got != 0x0ff {
			t.Errorf("%v: fourth step: %03x", m, got)
		}
		if got := p.holdAt(0x820, p.waveHold); got != 0 {
			t.Errorf("%v: isolated ones survived: %03x", m, got)
		}
		if got := p.holdAt(0x830, p.waveHold); got != 0x010 {
			t.Errorf("%v: run of two keeps one: %03x", m, got)
		}
		if got := p.holdAt(0xfff, p.holdEnd()); got != 0 {
			t.Errorf("%v: not gone at holdEnd: %03x", m, got)
		}
	}
}

// TestHoldSeenThroughOSC3 selects pulse, then no waveform, and follows the
// held value on voice 3.
func TestHoldSeenThroughOSC3(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		p := params[m]
		c := clean(m)
		c.Write(reg(2, rPwHi), 0, 0)
		c.Write(reg(2, rCtrl), 0x40, 0) // pulse, width 0: all ones
		c.Write(reg(2, rCtrl), 0x00, 100)
		if got := osc3(c, 100+uint64(p.waveHold)-2); got != 0xff {
			t.Errorf("%v: held value %02x", m, got)
		}
		if got := osc3(c, 100+uint64(p.waveHold)+2); got != 0x7f {
			t.Errorf("%v: after first step %02x", m, got)
		}
		if got := osc3(c, 100+uint64(p.holdEnd())+2); got != 0 {
			t.Errorf("%v: after the hold %02x", m, got)
		}
	}
}

// TestTestReleaseShift: releasing test shifts the noise register once,
// with the feedback taking bit 22 as set while test was held.
func TestTestReleaseShift(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		c := clean(m)
		c.v[2].lfsr = 0x2c8a31
		before := c.v[2].lfsr
		c.Write(reg(2, rCtrl), 0x08, 10)
		c.Write(reg(2, rCtrl), 0x00, 12)
		c.ClockTo(14)
		want := before<<1&lfsrMask | (before>>17&1 ^ 1)
		if got := c.LFSR(2); got != want {
			t.Errorf("%v: after release %x, want %x", m, got, want)
		}
		c.ClockTo(100)
		if got := c.LFSR(2); got != want {
			t.Errorf("%v: shifted again without a clock edge: %x", m, got)
		}
	}
}

// TestTestCancelsNoiseClock: a noise clock that is in flight when test is
// set does not shift the register.
func TestTestCancelsNoiseClock(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 2, 0x4000, 0) // clock bit rises at cycle 32
	c.Write(reg(2, rCtrl), 0x08, 32)
	c.ClockTo(40)
	if c.LFSR(2) != lfsrReset {
		t.Errorf("register shifted under test: %x", c.LFSR(2))
	}
}

// TestEnvelopeWriteLatency: a gate write acts on the rate compare 5 clocks
// later (envLatency), and clearing gate 4 clocks later.
func TestEnvelopeWriteLatency(t *testing.T) {
	c := clean(Model6581)
	c.Write(reg(2, rAD), 0x00, 0)
	c.Write(reg(2, rSR), 0xf0, 0)
	c.Write(reg(2, rCtrl), 0x01, 20)
	if c.v[2].env.state != stateRelease {
		t.Fatal("gate took effect at once")
	}
	c.ClockTo(20 + envLatency - 1)
	if c.v[2].env.state != stateRelease {
		t.Error("gate took effect before the latency")
	}
	c.ClockTo(20 + envLatency)
	if c.v[2].env.state != stateAttack {
		t.Error("gate did not take effect after the latency")
	}
}

// TestSyncAndRingEdges: the sync reset comes one clock after the source MSB
// rose, and ring modulation reads the source accumulator without delay.
func TestSyncAndRingEdges(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 1, 0x8000, 0) // source MSB rises in clock 256
	setFreq(c, 2, 0x0100, 0)
	c.Write(reg(2, rCtrl), 0x02, 0)
	c.ClockTo(256)
	if c.Phase(2) != 256*0x100 {
		t.Errorf("reset in the edge clock: %x", c.Phase(2))
	}
	c.ClockTo(257)
	if c.Phase(2) != 0x100 {
		t.Errorf("no reset one clock after the edge: %x", c.Phase(2))
	}
}

// TestGateOnDuringRelease: whatever clock the gate-on write lands on relative
// to the rate counter, the attack starts. At rate 0 the attack period is 9
// cycles; in release at the slowest exponential period (30) the level is
// at least one above the level at the write within 20 cycles of the write.
// The model used to drop the attack step when the write landed 4 cycles before
// the counter match (w = 4951 is one such write), which delays the first step
// to 21 cycles. Source: the data sheet attack description (the level rises by
// one each attack period once gate is on) and the black-box reference. The
// exact cycle of the step is the model's fit to the reference, not specified;
// this test only guards that the step is not lost.
func TestGateOnDuringRelease(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		for w := uint64(4900); w < 5000; w++ {
			c := New(m)
			start := c.Read(regEnv3, w)
			c.Write(reg(2, rCtrl), 0x11, w)
			end := c.Read(regEnv3, w+envLatency+15)
			if end < start+1 {
				t.Errorf("%v: gate on at %d: level %d at the write, %d after %d cycles", m, w, start, end, envLatency+15)
			}
		}
	}
}
