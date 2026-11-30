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
	longWindows       = [...][]float64{sineWindow(SamplesPerFrame), kbdWindow(SamplesPerFrame, 4)}
	shortWindows      = [...][]float64{sineWindow(shortFrame), kbdWindow(shortFrame, 6)}
	transitionWindows = [...][]float64{transitionWindow(shortWindows[0]), transitionWindow(shortWindows[1])}
)

func transitionWindow(short []float64) []float64 {
	window := make([]float64, SamplesPerFrame)
	copy(window[shortOffset:], short)
	for i := shortOffset + shortFrame; i < len(window); i++ {
		window[i] = 1
	}
	return window
}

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
	overlap     [][SamplesPerFrame]float64
	shape       [8]int
}

func (f *filterbank) synthesize(ch int, c *channelStream, dst []float32) {
	previousShape := f.shape[ch]
	f.shape[ch] = c.info.shape
	overlap := &f.overlap[ch]
	if c.info.maxSFB == 0 {
		// With no coded bands the inverse transform is zero. Drain the
		// preceding window's tail and retain this window's shape.
		for i, tail := range overlap {
			dst[i] = float32(tail / 32768)
		}
		clear(overlap[:])
		return
	}
	if c.info.sequence == eightShort {
		f.synthesizeShort(c, previousShape, overlap, dst)
		return
	}
	left, right := longWindows[previousShape], longWindows[c.info.shape]
	if c.info.sequence == longStop {
		left = transitionWindows[previousShape]
	}
	if c.info.sequence == longStart {
		right = transitionWindows[c.info.shape]
	}
	folded := f.long.inverseFolded(c.spectrum[:])
	const half = SamplesPerFrame / 2
	const scale = 1 / float64(SamplesPerFrame)
	// Apply the windows and overlap directly to the symmetric inverse
	// samples, without writing or rereading a full time-domain block.
	for i := range half {
		other := SamplesPerFrame - 1 - i
		head := folded[half+i] * scale
		tail := -folded[half-1-i] * scale
		dst[i] = float32((head*left[i] + overlap[i]) / 32768)
		dst[other] = float32((-head*left[other] + overlap[other]) / 32768)
		overlap[i] = tail * right[other]
		overlap[other] = tail * right[i]
	}
}

func (f *filterbank) synthesizeShort(c *channelStream, previousShape int, overlap *[SamplesPerFrame]float64, dst []float32) {
	var time [2 * SamplesPerFrame]float64
	var block [2 * shortFrame]float64
	for w := range 8 {
		offset := w * shortFrame
		f.short.inverse(block[:], c.spectrum[offset:offset+shortFrame])
		left := c.info.shape
		if w == 0 {
			left = previousShape
		}
		for i := range shortFrame {
			at := shortOffset + offset + i
			time[at] += block[i] * shortWindows[left][i]
			time[at+shortFrame] += block[shortFrame+i] * shortWindows[c.info.shape][shortFrame-1-i]
		}
	}
	for i := range dst {
		dst[i] = float32((time[i] + overlap[i]) / 32768)
		overlap[i] = time[i+SamplesPerFrame]
	}
}
