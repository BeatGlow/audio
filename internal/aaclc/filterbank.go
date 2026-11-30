package aaclc

import "math"

const (
	// SamplesPerFrame is the number of PCM samples per channel in a
	// 1024-line AAC-LC raw data block.
	SamplesPerFrame = 1024
	shortFrame      = SamplesPerFrame / 8
	shortOffset     = (SamplesPerFrame - shortFrame) / 2
)

const (
	onlyLong = iota
	longStart
	eightShort
	longStop
)

var (
	longWindows  = [...][]float64{sineWindow(SamplesPerFrame), kbdWindow(SamplesPerFrame, 4)}
	shortWindows = [...][]float64{sineWindow(shortFrame), kbdWindow(shortFrame, 6)}
)

func sineWindow(size int) []float64 {
	window := make([]float64, size)
	for i := range window {
		window[i] = math.Sin(math.Pi * (float64(i) + 0.5) / float64(2*size))
	}
	return window
}

func kbdWindow(size int, alpha float64) []float64 {
	window := make([]float64, size)
	var sum float64
	for i := 0; i <= size; i++ {
		position := 2*float64(i)/float64(size) - 1
		x := math.Pi * alpha * math.Sqrt(1-position*position)
		// Modified Bessel function I0 from its power series.
		term, value := 1.0, 1.0
		for k := 1.0; term > 1e-16*value; k++ {
			term *= (x / (2 * k)) * (x / (2 * k))
			value += term
		}
		sum += value
		if i < size {
			window[i] = sum
		}
	}
	for i := range window {
		window[i] = math.Sqrt(window[i] / sum)
	}
	return window
}

type filterbank struct {
	long, short *mdct
	overlap     [8][SamplesPerFrame]float64
	shape       [8]int
}

func (f *filterbank) synthesize(ch int, c *channelStream, dst []float32) {
	var time [2 * SamplesPerFrame]float64
	if c.info.sequence == eightShort {
		var block [2 * shortFrame]float64
		for w := range 8 {
			offset := w * shortFrame
			f.short.inverse(block[:], c.spectrum[offset:offset+shortFrame])
			left := c.info.shape
			if w == 0 {
				left = f.shape[ch]
			}
			for i := range shortFrame {
				at := shortOffset + offset + i
				time[at] += block[i] * shortWindows[left][i]
				time[at+shortFrame] += block[shortFrame+i] * shortWindows[c.info.shape][shortFrame-1-i]
			}
		}
	} else {
		f.long.inverse(time[:], c.spectrum[:])
		left, right := time[:SamplesPerFrame], time[SamplesPerFrame:]
		switch c.info.sequence {
		case longStop:
			clear(left[:shortOffset])
			for i, window := range shortWindows[f.shape[ch]] {
				left[shortOffset+i] *= window
			}
		default:
			for i, window := range longWindows[f.shape[ch]] {
				left[i] *= window
			}
		}
		switch c.info.sequence {
		case longStart:
			clear(right[shortOffset+shortFrame:])
			for i, window := range shortWindows[c.info.shape] {
				right[shortOffset+shortFrame-1-i] *= window
			}
		default:
			for i, window := range longWindows[c.info.shape] {
				right[SamplesPerFrame-1-i] *= window
			}
		}
	}
	f.shape[ch] = c.info.shape
	for i := range dst {
		dst[i] = float32((time[i] + f.overlap[ch][i]) / 32768)
		f.overlap[ch][i] = time[i+SamplesPerFrame]
	}
}
