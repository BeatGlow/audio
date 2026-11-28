package synth

import "math"

type pcmFilterState struct {
	enabled bool
	a, b, c float64
	recent  [2]float64
	older   [2]float64
}

func (f *pcmFilterState) configure(control PCMFilter, rate int) {
	cutoff := float64(control.Cutoff) * float64(control.Envelope)
	f.enabled = cutoff != 127*255 || control.Resonance != 0
	if !f.enabled {
		*f = pcmFilterState{}
		return
	}
	const filterStep = 24.0
	frequency := 110 * math.Exp2(0.25+cutoff/(filterStep*256))
	resonance := math.Pow(10, -float64(control.Resonance)*filterStep/(128*20))
	r := float64(rate) / (2 * math.Pi * frequency)
	d, e := resonance*r+resonance-1, r*r
	f.a = 1 / (1 + d + e)
	f.b = (d + 2*e) * f.a
	f.c = 1 - f.a - f.b
}

func (f *pcmFilterState) process(channel int, input float64) float64 {
	output := f.a*input + f.b*f.recent[channel] + f.c*f.older[channel]
	f.older[channel], f.recent[channel] = f.recent[channel], min(2, max(-2, output))
	return f.recent[channel]
}
