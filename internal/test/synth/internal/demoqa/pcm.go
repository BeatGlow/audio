// Package demoqa inspects rendered synth demos.
package demoqa

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Stereo16 checks a demo's WAV header and decodes both normalized planes.
func Stereo16(wav []byte, rate, frames int) (left, right []float64, err error) {
	le := binary.LittleEndian
	if len(wav) != 44+4*frames || string(wav[:4]) != "RIFF" ||
		string(wav[8:12]) != "WAVE" || le.Uint16(wav[20:]) != 1 ||
		le.Uint16(wav[22:]) != 2 || int(le.Uint32(wav[24:])) != rate ||
		le.Uint16(wav[34:]) != 16 || int(le.Uint32(wav[40:])) != 4*frames {
		return nil, nil, fmt.Errorf("expected %d frames of stereo %d Hz, 16-bit PCM", frames, rate)
	}
	left, right = make([]float64, frames), make([]float64, frames)
	for i := range left {
		offset := 44 + 4*i
		left[i] = float64(int16(le.Uint16(wav[offset:]))) / 32768
		right[i] = float64(int16(le.Uint16(wav[offset+2:]))) / 32768
	}
	return left, right, nil
}

// BandLevel measures the windowed amplitude of a frequency.
func BandLevel(samples []float64, hz float64, rate int) float64 {
	turn := 2 * math.Pi * hz / float64(rate)
	var real, imag float64
	for i, sample := range samples {
		window := .5 - .5*math.Cos(2*math.Pi*float64(i)/float64(len(samples)-1))
		real += sample * window * math.Cos(turn*float64(i))
		imag += sample * window * math.Sin(turn*float64(i))
	}
	return 4 * math.Hypot(real, imag) / float64(len(samples))
}
