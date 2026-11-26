//go:build (!arm64 && !amd64) || purego

package dsp

func butterflies(lowR, lowI, highR, highI, twiddleR, twiddleI []float32) {
	for i, wr := range twiddleR {
		wi, hr, hi := twiddleI[i], highR[i], highI[i]
		tr := float32(wr*hr) - float32(wi*hi)
		ti := float32(wr*hi) + float32(wi*hr)
		highR[i], highI[i] = lowR[i]-tr, lowI[i]-ti
		lowR[i], lowI[i] = lowR[i]+tr, lowI[i]+ti
	}
}

func convolve(samples, weights []Stereo) (out Stereo) {
	for i, weight := range weights {
		out[0] += float32(samples[i][0] * weight[0])
		out[1] += float32(samples[i][1] * weight[1])
	}
	return out
}

// RMSPower returns the per-channel sum of squared samples.
func RMSPower(samples []Stereo) (sum Stereo) {
	for _, sample := range samples {
		sum[0] += sample[0] * sample[0]
		sum[1] += sample[1] * sample[1]
	}
	return sum
}
