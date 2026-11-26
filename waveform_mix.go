package audio

import (
	"math"
	"math/bits"

	"github.com/BeatGlow/audio/codec"
)

const (
	waveFL uint32 = 1 << iota
	waveFR
	waveFC
	waveLFE
	waveBL
	waveBR
	waveFLC
	waveFRC
	waveBC
	waveSL
	waveSR
	waveTC
	waveTFL
	waveTFC
	waveTFR
	waveTBL
	waveTBC
	waveTBR
)

// Use WAVEFORMATEXTENSIBLE speaker positions, in increasing bit order.
// The default layouts for one to eight channels follow RFC 9639.
func waveformMix(channels int, mask uint32, aiff bool) []StereoSample {
	if channels == 1 {
		return []StereoSample{{Left: 1, Right: 1}}
	}

	mix := make([]StereoSample, channels)
	if aiff && channels == 6 {
		// AIFF's six-channel order is L, LC, C, R, RC, surround.
		for i, speaker := range [...]uint32{waveFL, waveFLC, waveFC, waveFR, waveFRC, waveBC} {
			mix[i] = waveformSpeaker(speaker)
		}
		return mix
	}
	if bits.OnesCount32(mask) != channels {
		switch channels {
		case 2:
			mask = waveFL | waveFR
		case 3:
			mask = waveFL | waveFR | waveFC
		case 4:
			mask = waveFL | waveFR | waveBL | waveBR
		case 5:
			mask = waveFL | waveFR | waveFC | waveBL | waveBR
		case 6:
			mask = waveFL | waveFR | waveFC | waveLFE | waveBL | waveBR
		case 7:
			mask = waveFL | waveFR | waveFC | waveLFE | waveBC | waveSL | waveSR
		case 8:
			mask = waveFL | waveFR | waveFC | waveLFE | waveBL | waveBR | waveSL | waveSR
		default:
			// Keep the established front pair when the rest is unspecified.
			mix[0].Left, mix[1].Right = 1, 1
			for i := 2; i < channels; i++ {
				mix[i] = StereoSample{Left: 0.5, Right: 0.5}
			}
			return mix
		}
	}
	for channel := range mix {
		speaker := uint32(1) << bits.TrailingZeros32(mask)
		mix[channel] = waveformSpeaker(speaker)
		mask &^= speaker
	}
	return mix
}

func waveformSpeaker(speaker uint32) StereoSample {
	const surround = 0.70710678
	switch speaker {
	case waveFL:
		return StereoSample{Left: 1}
	case waveFR:
		return StereoSample{Right: 1}
	case waveBL, waveFLC, waveSL, waveTFL, waveTBL:
		return StereoSample{Left: surround}
	case waveBR, waveFRC, waveSR, waveTFR, waveTBR:
		return StereoSample{Right: surround}
	case waveLFE:
		return StereoSample{}
	case waveFC, waveBC, waveTC, waveTFC, waveTBC:
		return StereoSample{Left: surround, Right: surround}
	default:
		return StereoSample{Left: 0.5, Right: 0.5}
	}
}

func waveformPeak(a, b StereoSample) StereoSample {
	return StereoSample{Left: max(a.Left, b.Left), Right: max(a.Right, b.Right)}
}

func waveformStereoMagnitude(sample StereoSample) StereoSample {
	return StereoSample{Left: waveformMagnitude(sample.Left), Right: waveformMagnitude(sample.Right)}
}

// measureDecodedWaveform consumes borrowed PCM with optional channel mixing
// weights in decoder order. A nil mix uses the default speaker layout.
func measureDecodedWaveform(decoder codec.Decoder, mix []StereoSample, wave *fileWaveform) error {
	channels, depth := decoder.Format()
	scale := float32(math.Ldexp(1, 1-depth))
	switch {
	case mix == nil && channels == 1:
		return decoder.Decode(func(block [][]int32) {
			for _, sample := range block[0] {
				value := float32(sample) * scale
				peak := max(value, -value)
				wave.add(StereoSample{Left: peak, Right: peak})
			}
		})
	case mix == nil && channels == 2:
		return decoder.Decode(func(block [][]int32) {
			left := block[0]
			right := block[1][:len(left)]
			for i, sample := range left {
				l, r := float32(sample)*scale, float32(right[i])*scale
				wave.add(StereoSample{Left: max(l, -l), Right: max(r, -r)})
			}
		})
	}
	if mix == nil {
		mix = waveformMix(channels, 0, false)
	}
	return decoder.Decode(func(block [][]int32) {
		addMixedIntegerWaveform(wave, block, mix, scale)
	})
}

func addMixedIntegerWaveform(wave *fileWaveform, block [][]int32, mix []StereoSample, scale float32) {
	for i := range block[0] {
		var sample StereoSample
		for channel, weights := range mix {
			value := float32(block[channel][i]) * scale
			sample.Left += value * weights.Left
			sample.Right += value * weights.Right
		}
		wave.add(waveformStereoMagnitude(sample))
	}
}

func addMixedFloatWaveform(wave *fileWaveform, block [][]float32, mix []StereoSample) {
	for i := range block[0] {
		var sample StereoSample
		for channel, weights := range mix {
			value := block[channel][i]
			addWeightedSample(&sample, value, weights)
		}
		wave.add(waveformStereoMagnitude(sample))
	}
}

// addWeightedSample ignores NaN and routes infinities only to channels
// with a nonzero weight. A disconnected channel must contribute silence.
func addWeightedSample(dst *StereoSample, value float32, weights StereoSample) {
	if value != value {
		return
	}
	if weights.Left != 0 {
		dst.Left += value * weights.Left
	}
	if weights.Right != 0 {
		dst.Right += value * weights.Right
	}
}
