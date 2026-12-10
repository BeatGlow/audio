package synth

import (
	"math"
	"testing"
)

// The paired filter render is on only on amd64, so this runs both paths on
// every architecture: rendering two filtering voices together must give the
// same bits as rendering them one at a time, or a mix would sound
// different on amd64 than on arm64.
func TestWavetablePairedFiltersMatchSingle(t *testing.T) {
	render := func(paired bool) (l, r []float32) {
		a := wtTestRegion(wtSine441)
		a.FilterCutoff, a.FilterQ = 3000, 6
		a.ModulationLFO = LFO{Frequency: 3}
		a.ModLFOToFilter = 600
		a.VolumeEnvelope = DAHDSR{Attack: 0.01, Sustain: 3, Release: 0.05}
		b := wtTestRegion(wtSine4410)
		b.KeyLo = 70 // keys 70 and up also start an unfiltered voice.
		e := wtTestEngine(wtTestTable(wtTestPreset(a, b)))
		e.pairFilters = paired
		for ch := range uint8(16) {
			e.setChannel(ch, channelParams{volume: 127, expression: 127, pan: uint8(ch * 8), reverb: 64, chorus: 32})
		}
		// Odd and even voice counts, released voices and new notes in
		// between, so pairs form, break up and leave a voice alone.
		for i := 0; i < 11; i++ {
			e.noteOn(uint8(i%16), uint8(50+3*i), uint8(40+7*i))
		}
		for _, n := range []int{100, 64, 333, 1} {
			bl, br := make([]float32, n), make([]float32, n)
			e.render(bl, br)
			l, r = append(l, bl...), append(r, br...)
		}
		e.noteOff(2, 56)
		e.noteOff(5, 65)
		e.noteOn(0, 90, 120)
		bl, br := make([]float32, 4096), make([]float32, 4096)
		e.render(bl, br)
		return append(l, bl...), append(r, br...)
	}
	sl, sr := render(false)
	pl, pr := render(true)
	loud := false
	for i := range sl {
		loud = loud || sl[i] != 0
		if math.Float32bits(sl[i]) != math.Float32bits(pl[i]) || math.Float32bits(sr[i]) != math.Float32bits(pr[i]) {
			t.Fatalf("frame %d: single %v %v, paired %v %v", i, sl[i], sr[i], pl[i], pr[i])
		}
	}
	if !loud {
		t.Fatal("the scenario rendered silence")
	}
}
