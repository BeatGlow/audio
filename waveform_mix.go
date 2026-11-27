package audio

import (
	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

func waveformMix(layout ChannelLayout) []StereoSample {
	if len(layout) == 1 {
		return []StereoSample{{Left: 1, Right: 1}}
	}
	mix := make([]StereoSample, len(layout))
	for i, channel := range layout {
		mix[i] = waveformSpeaker(channel)
	}
	// Unspecified channel layouts retain the established front pair.
	if len(layout) > 8 && layout[0] == "channel-1" && layout[1] == "channel-2" {
		mix[0], mix[1] = StereoSample{Left: 1}, StereoSample{Right: 1}
	}
	return mix
}

func waveformSpeaker(speaker Channel) StereoSample {
	const surround = 0.70710678
	switch speaker {
	case pcmformat.FrontLeft:
		return StereoSample{Left: 1}
	case pcmformat.FrontRight:
		return StereoSample{Right: 1}
	case pcmformat.BackLeft, pcmformat.SideLeft, codecpcm.FrontLeftOfCenter, codecpcm.TopFrontLeft, codecpcm.TopBackLeft:
		return StereoSample{Left: surround}
	case pcmformat.BackRight, pcmformat.SideRight, codecpcm.FrontRightOfCenter, codecpcm.TopFrontRight, codecpcm.TopBackRight:
		return StereoSample{Right: surround}
	case pcmformat.LFE:
		return StereoSample{}
	case pcmformat.FrontCenter, pcmformat.BackCenter, codecpcm.TopCenter, codecpcm.TopFrontCenter, codecpcm.TopBackCenter:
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

func addMixedIntegerWaveform(wave *fileWaveform, block [][]int32, start, end int, mix []StereoSample, scale, center float32) {
	for i := start; i < end; i++ {
		var sample StereoSample
		for channel, weights := range mix {
			value := (float32(block[channel][i]) - center) * scale
			sample.Left += value * weights.Left
			sample.Right += value * weights.Right
		}
		wave.add(waveformStereoMagnitude(sample))
	}
}

func addMixedFloatWaveform[T float32 | float64](wave *fileWaveform, block [][]T, start, end int, mix []StereoSample) {
	for i := start; i < end; i++ {
		var sample StereoSample
		for channel, weights := range mix {
			value := float32(block[channel][i])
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
