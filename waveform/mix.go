package waveform

import "github.com/BeatGlow/audio"

type stereoSample struct {
	left, right float32
}

func waveformMix(layout audio.Layout) []stereoSample {
	if len(layout) == 1 {
		return []stereoSample{{
			left:  1,
			right: 1,
		}}
	}
	mix := make([]stereoSample, len(layout))
	for i, channel := range layout {
		mix[i] = waveformSpeaker(channel)
	}
	// Unspecified channel layouts retain the established front pair.
	if len(layout) > 8 && layout[0] == "channel-1" && layout[1] == "channel-2" {
		mix[0], mix[1] = stereoSample{left: 1}, stereoSample{right: 1}
	}
	return mix
}

func waveformSpeaker(speaker audio.Channel) stereoSample {
	const surround = 0.70710678
	switch speaker {
	case audio.FrontLeft:
		return stereoSample{left: 1}
	case audio.FrontRight:
		return stereoSample{right: 1}
	case audio.BackLeft, audio.SideLeft, audio.FrontLeftOfCenter, audio.TopFrontLeft, audio.TopBackLeft:
		return stereoSample{left: surround}
	case audio.BackRight, audio.SideRight, audio.FrontRightOfCenter, audio.TopFrontRight, audio.TopBackRight:
		return stereoSample{right: surround}
	case audio.Subwoofer:
		return stereoSample{}
	case audio.FrontCenter, audio.BackCenter, audio.TopCenter, audio.TopFrontCenter, audio.TopBackCenter:
		return stereoSample{
			left:  surround,
			right: surround,
		}
	default:
		return stereoSample{
			left:  0.5,
			right: 0.5,
		}
	}
}

func waveformPeak(a, b stereoSample) stereoSample {
	return stereoSample{
		left:  max(a.left, b.left),
		right: max(a.right, b.right),
	}
}

func waveformStereoMagnitude(sample stereoSample) stereoSample {
	return stereoSample{
		left:  waveformMagnitude(sample.left),
		right: waveformMagnitude(sample.right),
	}
}

func addMixedWaveform(wave *fileWaveform, block audio.Buffer[float32], start, end int, mix []stereoSample) {
	for i := start; i < end; i++ {
		var sample stereoSample
		for channel, weights := range mix {
			value := block[channel][i]
			addWeightedSample(&sample, value, weights)
		}
		wave.add(waveformStereoMagnitude(sample))
	}
}

// addWeightedSample ignores NaN and routes infinities only to channels
// with a nonzero weight. A disconnected channel must contribute silence.
func addWeightedSample(dst *stereoSample, value float32, weights stereoSample) {
	if value != value {
		return
	}
	if weights.left != 0 {
		dst.left += value * weights.left
	}
	if weights.right != 0 {
		dst.right += value * weights.right
	}
}
