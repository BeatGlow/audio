//go:build (!amd64 && !arm64) || purego

package dsp

import "math"

func spectrumMagnitudes(dstL, dstR, real, imag []float32, gain float32) {
	size := len(real)
	for k := 1; k < size/2; k++ {
		x, y := real[k], imag[k]
		mirrorX, mirrorY := real[size-k], imag[size-k]
		lr, li := x+mirrorX, y-mirrorY
		rr, ri := y+mirrorY, mirrorX-x
		leftPower := float32(lr*lr) + float32(li*li)
		rightPower := float32(rr*rr) + float32(ri*ri)
		dstL[k] = float32(math.Sqrt(float64(leftPower))) * gain
		dstR[k] = float32(math.Sqrt(float64(rightPower))) * gain
	}
}
