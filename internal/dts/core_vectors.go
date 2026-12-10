package dts

import _ "embed"

// ETSI TS 102 114 Annex D.10 describes the vector order and scaling.
// See CORE.md for the data sources and hashes.

//go:embed tables/adpcm-q13.bin
var coreADPCMBook string

//go:embed tables/hf-vq-q4.bin
var coreHFVectors string

func corePredictionTaps(vector int) [4]int16 {
	var taps [4]int16
	for i := range taps {
		offset := vector*8 + i*2
		taps[i] = int16(uint16(coreADPCMBook[offset]) | uint16(coreADPCMBook[offset+1])<<8)
	}
	return taps
}

type corePredictorHistory [maxCoreCoded]coreChannelHistory

type coreChannelHistory [coreSubbands][4]float64

// Annex C.3.3 adds the weighted four most recent subband samples to
// each residual. Keep the history even when a subframe uses no predictor.
func (h *coreChannelHistory) restore(samples [][coreSubbands]float64, prediction *[coreSubbands][4]int16, bands int) {
	for band := range bands {
		taps := prediction[band]
		if taps != [4]int16{} {
			var coefficients [4]float64
			for i, tap := range taps {
				coefficients[i] = float64(tap) / 8192
			}
			recent := h[band]
			for i := range samples {
				value := clipCoreSampleFloat(samples[i][band] +
					coefficients[0]*recent[0] + coefficients[1]*recent[1] +
					coefficients[2]*recent[2] + coefficients[3]*recent[3])
				samples[i][band] = value
				recent = [4]float64{value, recent[0], recent[1], recent[2]}
			}
		}
		for i := range h[band] {
			h[band][i] = samples[len(samples)-1-i][band]
		}
	}
	clear(h[bands:])
}
