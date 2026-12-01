package bitstream

import "time"

func resizePlanes[T int32 | float32 | float64](planes [][]T, channels, frames int) [][]T {
	if len(planes) == 0 {
		planes = make([][]T, channels)
	}
	for ch := range planes {
		if cap(planes[ch]) < frames {
			planes[ch] = make([]T, frames)
		} else {
			planes[ch] = planes[ch][:frames]
		}
	}
	return planes
}

func durationSamples(d time.Duration, rate int) int64 {
	seconds, fraction := d/time.Second, d%time.Second
	return int64(seconds)*int64(rate) + (int64(fraction)*int64(rate)+int64(time.Second)/2)/int64(time.Second)
}
