package aaclc

import "math"

const (
	noiseBook     = 13
	intensityBack = 14
	intensityBook = 15
)

type windowInfo struct {
	offsets  []int
	groups   [8]int
	count    int
	size     int
	maxSFB   int
	sequence int
	shape    int
}

func readWindowInfo(b *bitReader, rateIndex int) windowInfo {
	if b.read(1) != 0 {
		b.err = errInvalidWindow
	}
	info := windowInfo{
		sequence: b.read(2),
		shape:    b.read(1),
		count:    1,
		groups:   [8]int{1},
	}
	if info.sequence == eightShort {
		info.offsets = shortOffsets[rateIndex]
		info.size = shortFrame
		info.maxSFB = b.read(4)
		grouping := b.read(7)
		for window := 1; window < 8; window++ {
			if grouping&(1<<(7-window)) == 0 {
				info.count++
			}
			info.groups[info.count-1]++
		}
	} else {
		info.offsets = longBands(rateIndex)
		info.size = SamplesPerFrame
		info.maxSFB = b.read(6)
		if b.read(1) != 0 {
			b.err = unsupported("prediction in AAC-LC")
		}
	}
	if b.err == nil && info.maxSFB >= len(info.offsets) {
		b.err = errInvalidWindow
	}
	return info
}

type scaleBand struct {
	book  uint8
	value int16
}

type channelStream struct {
	info     windowInfo
	bands    [8][64]scaleBand
	spectrum [SamplesPerFrame]float64
	tns      [8][3]tnsFilter
	hasTNS   bool
}

func (c *channelStream) read(b *bitReader, rateIndex int, shared *windowInfo, right, reconstruct bool) {
	gain := b.read(8)
	if shared != nil {
		c.info = *shared
	} else {
		c.info = readWindowInfo(b, rateIndex)
	}
	if b.err != nil {
		return
	}
	c.readSections(b, right)
	c.readScales(b, gain)
	pulses, count := c.readPulses(b)
	c.hasTNS = b.read(1) != 0
	if c.hasTNS {
		if reconstruct {
			clear(c.tns[:])
		}
		c.readTNS(b, rateIndex, reconstruct)
	}
	if b.read(1) != 0 {
		b.err = unsupported("gain control in AAC-LC")
	}
	if b.err != nil {
		return
	}
	if !reconstruct {
		c.readSpectrum(b, nil)
		return
	}
	if c.info.maxSFB == 0 {
		return
	}
	// The parser overwrites active band metadata. Clear the spectrum
	// separately so uncoded bands cannot retain coefficients.
	clear(c.spectrum[:])
	var spectrum [SamplesPerFrame]int
	c.readSpectrum(b, &spectrum)
	for _, pulse := range pulses[:count] {
		if spectrum[pulse.bin] > 0 {
			spectrum[pulse.bin] += pulse.amplitude
		} else {
			spectrum[pulse.bin] -= pulse.amplitude
		}
	}
	c.inverseQuantize(&spectrum)
}

func (c *channelStream) readSections(b *bitReader, right bool) {
	lengthBits := 5
	if c.info.sequence == eightShort {
		lengthBits = 3
	}
	escape := 1<<lengthBits - 1
	for group := range c.info.count {
		for band := 0; band < c.info.maxSFB && b.err == nil; {
			book := b.read(4)
			if book == 12 || !right && book >= intensityBack {
				b.err = errInvalidCodeword
				return
			}
			start := band
			for {
				increment := b.read(lengthBits)
				band += increment
				if band > c.info.maxSFB || b.err != nil {
					if b.err == nil {
						b.err = errInvalidWindow
					}
					return
				}
				if increment != escape {
					break
				}
			}
			if start == band {
				b.err = errInvalidWindow
				return
			}
			for i := start; i < band; i++ {
				c.bands[group][i].book = uint8(book)
			}
		}
	}
}

func (c *channelStream) readScales(b *bitReader, gain int) {
	scale, noise, intensity := gain, gain-90, 0
	firstNoise := true
	for group := range c.info.count {
		for i := range c.info.maxSFB {
			if b.err != nil {
				return
			}
			band := &c.bands[group][i]
			switch band.book {
			case 0:
			case noiseBook:
				if firstNoise {
					noise += b.read(9) - 256
					firstNoise = false
				} else {
					noise += scaleFactorBook.read(b) - 60
				}
				band.value = int16(min(max(noise, -100), 155))
			case intensityBack, intensityBook:
				intensity += scaleFactorBook.read(b) - 60
				band.value = int16(min(max(intensity, -155), 100))
			default:
				scale += scaleFactorBook.read(b) - 60
				if b.err == nil && (scale < 0 || scale > 255) {
					b.err = errInvalidScale
					return
				}
				band.value = int16(scale)
			}
		}
	}
}

type spectralPulse struct {
	bin       int
	amplitude int
}

func (c *channelStream) readPulses(b *bitReader) (pulses [4]spectralPulse, count int) {
	if b.read(1) == 0 {
		return pulses, 0
	}
	count = b.read(2) + 1
	start := b.read(6)
	if b.err != nil {
		return pulses, 0
	}
	if c.info.sequence == eightShort || start >= len(c.info.offsets)-1 {
		b.err = errInvalidWindow
		return pulses, 0
	}
	bin := c.info.offsets[start]
	for i := range count {
		bin += b.read(5)
		amplitude := b.read(4)
		if bin >= SamplesPerFrame {
			b.err = errInvalidWindow
			return pulses, 0
		}
		pulses[i] = spectralPulse{bin: bin, amplitude: amplitude}
	}
	return pulses, count
}

func (c *channelStream) readSpectrum(b *bitReader, dst *[SamplesPerFrame]int) {
	window := 0
	for group, windows := range c.info.groups[:c.info.count] {
		for band, coded := range c.bands[group][:c.info.maxSFB] {
			if coded.book == 0 || coded.book >= noiseBook {
				continue
			}
			low, high := c.info.offsets[band], c.info.offsets[band+1]
			if dst == nil {
				width := spectralBookShapes[coded.book].width
				for coefficients := (high - low) * windows; coefficients > 0 && b.err == nil; coefficients -= width {
					skipTuple(b, int(coded.book))
				}
				continue
			}
			for w := window; w < window+windows; w++ {
				start := w * c.info.size
				for at := start + low; at < start+high && b.err == nil; {
					values, width := readTuple(b, int(coded.book))
					copy(dst[at:at+width], values[:width])
					at += width
				}
			}
		}
		window += windows
	}
}

var spectralGains = func() [256]float64 {
	var gains [256]float64
	for i := range gains {
		gains[i] = math.Exp2(float64(i-100) / 4)
	}
	return gains
}()

const cachedMagnitude = 256

// Most coefficients fit in this small table. Preserve the same formula
// for larger magnitudes from escape codes or pulse data.
var inverseQuantized = func() [2*cachedMagnitude + 1]float64 {
	var values [2*cachedMagnitude + 1]float64
	for i := range values {
		values[i] = inverseQuantizeValue(i - cachedMagnitude)
	}
	return values
}()

func inverseQuantizeValue(q int) float64 {
	value := float64(q)
	return value * math.Cbrt(math.Abs(value))
}

func (c *channelStream) inverseQuantize(src *[SamplesPerFrame]int) {
	window := 0
	for group, windows := range c.info.groups[:c.info.count] {
		for band, coded := range c.bands[group][:c.info.maxSFB] {
			if coded.book == 0 || coded.book >= noiseBook {
				continue
			}
			low, high := c.info.offsets[band], c.info.offsets[band+1]
			gain := spectralGains[coded.value]
			for w := window; w < window+windows; w++ {
				start := w * c.info.size
				for at := start + low; at < start+high; at++ {
					q := src[at]
					if index := uint(q + cachedMagnitude); index < uint(len(inverseQuantized)) {
						c.spectrum[at] = inverseQuantized[index] * gain
					} else {
						c.spectrum[at] = inverseQuantizeValue(q) * gain
					}
				}
			}
		}
		window += windows
	}
}
