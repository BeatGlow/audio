package waveform

import "github.com/BeatGlow/audio"

func waveformMix(layout audio.Layout) []audio.StereoSample {
	if len(layout) == 1 {
		return []audio.StereoSample{{
			Left:  1,
			Right: 1,
		}}
	}
	mix := make([]audio.StereoSample, len(layout))
	for i, channel := range layout {
		mix[i] = waveformSpeaker(channel)
	}
	// Unspecified channel layouts retain the established front pair.
	if len(layout) > 8 && layout[0] == "channel-1" && layout[1] == "channel-2" {
		mix[0], mix[1] = audio.StereoSample{Left: 1}, audio.StereoSample{Right: 1}
	}
	return mix
}

func waveformSpeaker(speaker audio.Channel) audio.StereoSample {
	const surround = 0.70710678
	switch speaker {
	case audio.FrontLeft:
		return audio.StereoSample{Left: 1}
	case audio.FrontRight:
		return audio.StereoSample{Right: 1}
	case audio.BackLeft, audio.SideLeft, audio.FrontLeftOfCenter, audio.TopFrontLeft, audio.TopBackLeft:
		return audio.StereoSample{Left: surround}
	case audio.BackRight, audio.SideRight, audio.FrontRightOfCenter, audio.TopFrontRight, audio.TopBackRight:
		return audio.StereoSample{Right: surround}
	case audio.Subwoofer:
		return audio.StereoSample{}
	case audio.FrontCenter, audio.BackCenter, audio.TopCenter, audio.TopFrontCenter, audio.TopBackCenter:
		return audio.StereoSample{
			Left:  surround,
			Right: surround,
		}
	default:
		return audio.StereoSample{
			Left:  0.5,
			Right: 0.5,
		}
	}
}

func waveformPeak(a, b audio.StereoSample) audio.StereoSample {
	return audio.StereoSample{
		Left:  max(a.Left, b.Left),
		Right: max(a.Right, b.Right),
	}
}

func waveformStereoMagnitude(sample audio.StereoSample) audio.StereoSample {
	return audio.StereoSample{
		Left:  waveformMagnitude(sample.Left),
		Right: waveformMagnitude(sample.Right),
	}
}

func addMixedWaveform(wave *fileWaveform, block audio.Buffer[float32], start, end int, mix []audio.StereoSample) {
	for i := start; i < end; i++ {
		var sample audio.StereoSample
		for channel, weights := range mix {
			value := block[channel][i]
			addWeightedSample(&sample, value, weights)
		}
		wave.add(waveformStereoMagnitude(sample))
	}
}

// addWeightedSample ignores NaN and routes infinities only to channels
// with a nonzero weight. A disconnected channel must contribute silence.
func addWeightedSample(dst *audio.StereoSample, value float32, weights audio.StereoSample) {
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
