package dts

import (
	"fmt"
	"math/bits"
)

func coreBandScale(channel coreChannelCoding, index int, rms uint32, fixed bool) float64 {
	adjustment := 1.0
	if index <= len(channel.sampleBooks) && channel.sampleBooks[index-1] != nil {
		adjustment = channel.adjustment[index-1]
	}
	step := coreLossyStep[index]
	if !fixed {
		return float64(rms) * (float64(step) / (1 << 22) * adjustment)
	}
	adjustedRMS := int64(rms) * int64(16*adjustment) >> 4
	product := adjustedRMS * int64(step)
	trimBits := max(bits.Len64(uint64(product))-23, 0)
	return float64(product >> trimBits << trimBits)
}

func coreScalar(quantum int, scale float64, fixed bool) float64 {
	if !fixed {
		return clipCoreSampleFloat(float64(quantum) * scale)
	}
	return float64(clipCoreSample((int64(quantum)*int64(scale) + (1 << 21)) >> 22))
}

func readCoreLFEFixed(r *bitReader, dst []float64) error {
	for i := range dst {
		dst[i] = float64(int8(r.Read(8)))
	}
	index := int(r.Read(8))
	if r.Err != nil {
		return r.Err
	}
	if index >= len(coreRMS7) {
		return fmt.Errorf("%w: DTS Core LFE scale factor %d", ErrInvalid, index)
	}
	scale := roundCoreQ23(int64(coreRMS7[index]) * fixedLFEQuantizer)
	for i := range dst {
		dst[i] = float64(clipCoreSample((int64(dst[i]) * scale) >> 4))
	}
	return nil
}

func restoreCoreADPCMFixed(h *coreChannelHistory, samples [][coreSubbands]float64, prediction *[coreSubbands][4]int16, bands int) {
	for band := range bands {
		taps := prediction[band]
		if taps != [4]int16{} {
			var recent [4]int64
			for i, x := range h[band] {
				recent[i] = int64(x)
			}
			for i := range samples {
				var dot int64
				for j, c := range taps {
					dot += recent[j] * int64(c)
				}
				sample := clipCoreSample(int64(samples[i][band]) + ((dot + (1 << 12)) >> 13))
				samples[i][band] = float64(sample)
				recent = [4]int64{int64(sample), recent[0], recent[1], recent[2]}
			}
		}
		for i := range h[band] {
			h[band][i] = samples[len(samples)-1-i][band]
		}
	}
	clear(h[bands:])
}

// Subband samples are limited to signed 24 bits after dequantization and
// after prediction, as in the fixed-point path.
func clipCoreSampleFloat(v float64) float64 { return max(-(1 << 23), min((1<<23)-1, v)) }
