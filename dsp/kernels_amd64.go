//go:build !purego

package dsp

import "golang.org/x/sys/cpu"

//go:noescape
func butterfliesAVX(lowR, lowI, highR, highI, twiddleR, twiddleI *float32, count int)

//go:noescape
func convolveFMA(samples, weights, dst *Stereo, frames int)

//go:noescape
func rmsPowerAVX(samples *Stereo, frames int, dst *Stereo)

func butterflies(lowR, lowI, highR, highI, twiddleR, twiddleI []float32) {
	if !cpu.X86.HasAVX {
		for i, wr := range twiddleR {
			wi, hr, hi := twiddleI[i], highR[i], highI[i]
			tr := float32(wr*hr) - float32(wi*hi)
			ti := float32(wr*hi) + float32(wi*hr)
			highR[i], highI[i] = lowR[i]-tr, lowI[i]-ti
			lowR[i], lowI[i] = lowR[i]+tr, lowI[i]+ti
		}
		return
	}
	butterfliesAVX(&lowR[0], &lowI[0], &highR[0], &highI[0], &twiddleR[0], &twiddleI[0], len(twiddleR))
}

func convolve(samples, weights []Stereo) (dst Stereo) {
	if !cpu.X86.HasAVX || !cpu.X86.HasFMA {
		for i, weight := range weights {
			dst[0] += float32(samples[i][0] * weight[0])
			dst[1] += float32(samples[i][1] * weight[1])
		}
		return dst
	}
	convolveFMA(&samples[0], &weights[0], &dst, len(weights))
	return dst
}

// RMSPower returns the per-channel sum of squared samples.
func RMSPower(samples []Stereo) (sum Stereo) {
	if !cpu.X86.HasAVX || len(samples) < 16 {
		for _, sample := range samples {
			sum[0] += sample[0] * sample[0]
			sum[1] += sample[1] * sample[1]
		}
		return sum
	}
	vectorFrames := len(samples) / 16 * 16
	if vectorFrames > 0 {
		rmsPowerAVX(&samples[0], vectorFrames, &sum)
	}
	for _, sample := range samples[vectorFrames:] {
		sum[0] += sample[0] * sample[0]
		sum[1] += sample[1] * sample[1]
	}
	return sum
}
