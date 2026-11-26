//go:build !purego

package dsp

//go:noescape
func butterfliesNEON(lowR, lowI, highR, highI, twiddleR, twiddleI *float32, groups int)

//go:noescape
func convolveNEON(samples, weights, dst *Stereo, pairs int)

//go:noescape
func rmsPowerNEON(samples *Stereo, pairs int, dst *Stereo)

func butterflies(lowR, lowI, highR, highI, twiddleR, twiddleI []float32) {
	vectorLen := len(twiddleR) / 4 * 4
	if vectorLen > 0 {
		butterfliesNEON(&lowR[0], &lowI[0], &highR[0], &highI[0], &twiddleR[0], &twiddleI[0], vectorLen/4)
	}
	for i := vectorLen; i < len(twiddleR); i++ {
		wr, wi, hr, hi := twiddleR[i], twiddleI[i], highR[i], highI[i]
		tr := float32(wr*hr) - float32(wi*hi)
		ti := float32(wr*hi) + float32(wi*hr)
		highR[i], highI[i] = lowR[i]-tr, lowI[i]-ti
		lowR[i], lowI[i] = lowR[i]+tr, lowI[i]+ti
	}
}

func convolve(samples, weights []Stereo) (dst Stereo) {
	vectorLen := len(weights) / 2 * 2
	if vectorLen > 0 {
		convolveNEON(&samples[0], &weights[0], &dst, vectorLen/2)
	}
	if vectorLen < len(weights) {
		sample, weight := samples[vectorLen], weights[vectorLen]
		dst[0] += float32(sample[0] * weight[0])
		dst[1] += float32(sample[1] * weight[1])
	}
	return dst
}

// RMSPower returns the per-channel sum of squared samples.
func RMSPower(samples []Stereo) (sum Stereo) {
	vectorFrames := len(samples) / 8 * 8
	if vectorFrames > 0 {
		rmsPowerNEON(&samples[0], vectorFrames/8, &sum)
	}
	for _, sample := range samples[vectorFrames:] {
		sum[0] += sample[0] * sample[0]
		sum[1] += sample[1] * sample[1]
	}
	return sum
}
