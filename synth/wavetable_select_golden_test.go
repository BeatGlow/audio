package synth

import (
	"testing"
)

// wtGoldenRender plays three regions with key, velocity and exclusive class
// ranges and returns the interleaved stereo output.
func wtGoldenRender() []float32 {
	a := wtTestRegion(wtSine441)
	a.VolumeEnvelope = DAHDSR{Attack: 0.01, Decay: 0.5, Sustain: 12, Release: 0.2}
	a.KeyHi = 70
	b := wtTestRegion(wtSine4410)
	b.FilterCutoff, b.FilterQ = 2500, 4
	b.ExclusiveClass = 3
	b.KeyLo, b.VelLo = 50, 40
	c := wtTestRegion(wtConstant)
	c.Attenuation = 9
	c.Loop = RegionLoopSustain
	c.VelHi = 90
	c.ExclusiveClass = 3
	e := wtTestEngine(wtTestTable(wtTestPreset(a, b, c)))
	e.gain = wtMasterGain
	type step struct {
		at         int
		on         bool
		ch, key, v uint8
	}
	steps := []step{
		{0, true, 0, 60, 100}, {100, true, 1, 64, 50}, {3000, true, 0, 66, 127},
		{5000, false, 0, 60, 0}, {7000, true, 0, 60, 30}, {7001, true, 0, 60, 100},
		{9000, false, 0, 66, 0}, {12000, true, 1, 55, 90}, {15000, false, 1, 64, 0},
		{20000, false, 0, 60, 0}, {21000, true, 0, 52, 80}, {30000, false, 1, 55, 0},
	}
	var out []float32
	pos, si := 0, 0
	l, r := make([]float32, 777), make([]float32, 777)
	for pos < 60000 {
		n := len(l)
		if si < len(steps) && steps[si].at < pos+n {
			n = max(steps[si].at-pos, 0)
		}
		e.render(l[:n], r[:n])
		for i := 0; i < n; i++ {
			out = append(out, l[i], r[i])
		}
		pos += n
		for si < len(steps) && steps[si].at <= pos {
			s := steps[si]
			if s.on {
				e.noteOn(s.ch, s.key, s.v)
			} else {
				e.noteOff(s.ch, s.key)
			}
			si++
		}
	}
	return out
}

func TestWavetableZeroSelectionIsUnchanged(t *testing.T) {
	// A zero Selection renders as before region selection existed.
	// Golden values from our own output, a regression guard only.
	checkRMS(t, wtGoldenRender(), []float64{
		0.105368748, 0.0965975867, 0.112575369, 0.127709605,
		0.0781060806, 0.0774721198, 0.0775217185, 0.0775416169,
	})
}
