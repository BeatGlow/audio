package waveform

import (
	"math"

	"github.com/BeatGlow/audio"
)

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

// addMixedWaveform adds frames start to end of block. Frames that share a
// bin reduce to one peak first, which gives the same result as adding them
// one at a time: the magnitude clamps to one and the peak is a maximum.
func addMixedWaveform(wave *fileWaveform, block audio.Buffer[float32], start, end int, mix []stereoSample) {
	left, right := directChannel(mix, true), directChannel(mix, false)
	for start < end {
		n := min(end-start, wave.room())
		var peak stereoSample
		if left >= 0 && right >= 0 {
			peak.left = peakMagnitude(block[left][start : start+n])
			if right == left {
				peak.right = peak.left
			} else {
				peak.right = peakMagnitude(block[right][start : start+n])
			}
		} else {
			for i := start; i < start+n; i++ {
				var sample stereoSample
				for channel, weights := range mix {
					addWeightedSample(&sample, block[channel][i], weights)
				}
				peak = waveformPeak(peak, waveformStereoMagnitude(sample))
			}
		}
		wave.addPeak(peak, n)
		start += n
	}
}

// directChannel returns the one channel that feeds a side with weight one,
// or -1 when the side mixes several channels or scales one.
func directChannel(mix []stereoSample, left bool) int {
	found := -1
	for channel, weights := range mix {
		w := weights.right
		if left {
			w = weights.left
		}
		switch {
		case w == 0:
		case w == 1 && found < 0:
			found = channel
		default:
			return -1
		}
	}
	return found
}

// peakMagnitude returns the largest magnitude in samples, clamped to one,
// as waveformMagnitude gives each sample. NaN fails every comparison, so it
// adds nothing.
func peakMagnitude(samples []float32) float32 {
	var m0, m1, m2, m3 float32
	i := 0
	for ; i+4 <= len(samples); i += 4 {
		s := samples[i : i+4 : i+4]
		m0 = maxMagnitude(m0, s[0])
		m1 = maxMagnitude(m1, s[1])
		m2 = maxMagnitude(m2, s[2])
		m3 = maxMagnitude(m3, s[3])
	}
	for ; i < len(samples); i++ {
		m0 = maxMagnitude(m0, samples[i])
	}
	return min(1, maxMagnitude(maxMagnitude(m0, m1), maxMagnitude(m2, m3)))
}

func maxMagnitude(m, v float32) float32 {
	if v = abs32(v); v > m {
		return v
	}
	return m
}

func abs32(v float32) float32 {
	return math.Float32frombits(math.Float32bits(v) &^ (1 << 31))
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
