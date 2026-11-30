package wma

import "math"

func noiseBoundary(version, rate int, bps, weighted float64) float64 {
	if version == 2 {
		for _, candidate := range [...]int{44100, 22050, 16000, 11025, 8000} {
			if rate >= candidate {
				rate = candidate
				break
			}
		}
	}
	switch rate {
	case 44100:
		if weighted < 0.61 {
			return 0.4
		}
	case 22050:
		switch {
		case weighted < 0.72:
			return 0.6
		case weighted < 1.16:
			return 0.7
		}
	case 16000:
		if bps > 0.5 {
			return 0.5
		}
		return 0.3
	case 11025:
		return 0.7
	case 8000:
		switch {
		case bps <= 0.625:
			return 0.5
		case bps <= 0.75:
			return 0.65
		}
	default:
		switch {
		case bps >= 0.8:
			return 0.75
		case bps >= 0.6:
			return 0.6
		default:
			return 0.5
		}
	}
	return 0
}

func (d *Decoder) makeShape(index int) blockShape {
	size := 1 << (d.frameBits - index)
	shape := blockShape{
		size: size, window: make([]float32, size),
		rotation: make([]complex128, size), phase: make([]complex128, 2*size),
	}
	step := math.Pi / float64(2*size)
	for i := range shape.window {
		shape.window[i] = float32(math.Sin(step * (float64(i) + 0.5)))
		sine, cosine := math.Sincos(-step * float64(i))
		shape.rotation[i] = complex(cosine, sine)
	}
	for i := range shape.phase {
		sine, cosine := math.Sincos(-step * (float64(i+size/2) + 0.5))
		shape.phase[i] = complex(cosine, sine)
	}
	rate := d.format.RateHz
	row := d.frameBits - index - 7
	start := 0
	if d.version == 2 && rate >= 22050 && row < 3 {
		bands := bands22050[row]
		switch {
		case rate >= 44100:
			bands = bands44100[row]
		case rate >= 32000:
			bands = bands32000[row]
		}
		for _, width := range bands {
			end := start + int(width)
			shape.bands = append(shape.bands, band{start: start, end: end})
			start = end
		}
	} else {
		for _, hz := range criticalFrequencies {
			scaled := float64(size) * 2 * float64(hz) / float64(rate)
			if d.version == 2 {
				scaled = 4 * math.Round(scaled/4)
			}
			end := min(size, int(math.Round(scaled)))
			if end > start {
				shape.bands = append(shape.bands, band{start: start, end: end})
				start = end
			}
			if end == size {
				break
			}
		}
	}
	if d.noiseTop != 0 {
		from, to := int(math.Round(float64(size)*d.noiseTop)), d.lastCoefficient(shape)
		for _, b := range shape.bands {
			lo, hi := max(from, b.start), min(to, b.end)
			if lo < hi {
				shape.high = append(shape.high, band{start: lo, end: hi})
			}
		}
	}
	return shape
}

func (d *Decoder) firstCoefficient() int {
	if d.version == 1 {
		return 3
	}
	return 0
}

func (d *Decoder) lastCoefficient(shape blockShape) int {
	n := 1 << d.frameBits
	return (n - n*9/100) / (n / shape.size)
}

func (d *Decoder) readNoise(r *bitReader, shape blockShape, coded [2]bool) {
	for i := range d.channels {
		if coded[i] {
			for j := range shape.high {
				d.channels[i].noisy[j] = r.read(1) != 0
			}
		}
	}
	for i := range d.channels {
		if !coded[i] {
			continue
		}
		channel := &d.channels[i]
		first := true
		gain := 0
		for j := range shape.high {
			if !channel.noisy[j] {
				continue
			}
			if first {
				gain = r.read(7) - 19
				first = false
			} else {
				gain += books().gain.read(r) - 18
			}
			channel.gains[j] = gain
		}
	}
}

func (d *Decoder) readExponents(r *bitReader, shape blockShape, coded [2]bool) error {
	present := shape.size == 1<<d.frameBits || r.read(1) != 0
	for i := range d.channels {
		if !coded[i] {
			continue
		}
		channel := &d.channels[i]
		if !present {
			if channel.scaleSize == 0 {
				return malformed("reused exponents before initialization")
			}
			continue
		}
		channel.scaleSize = shape.size
		channel.maximum = 0
		if d.flags&usesVLC != 0 {
			if err := d.readScaleBands(r, shape, channel); err != nil {
				return err
			}
			continue
		}
		d.readLSP(r, channel)
	}
	return r.err
}

var exponentValues = func() [156]float64 {
	var values [156]float64
	for i := range values {
		values[i] = math.Pow(10, float64(i-60)/16)
	}
	return values
}()

func (d *Decoder) readScaleBands(r *bitReader, shape blockShape, channel *channelState) error {
	index := 36
	if d.version == 1 {
		index = r.read(5) + 10
	}
	codebook := books().scale
	for i, band := range shape.bands {
		if i != 0 || d.version == 2 {
			index += codebook.read(r) - 60
		}
		if r.err != nil {
			return r.err
		}
		if index < -60 || index > 95 {
			return malformed("exponent index %d is out of range", index)
		}
		value := exponentValues[index+60]
		channel.maximum = max(channel.maximum, value)
		for j := band.start; j < band.end; j++ {
			channel.exponents[j] = value
		}
	}
	return nil
}

func (d *Decoder) readLSP(r *bitReader, channel *channelState) {
	var points [10]float64
	for i := range points {
		width := 4
		if i == 0 || i >= 8 {
			width = 3
		}
		points[i] = lspCoefficients[i][r.read(width)]
	}
	for i := range channel.scaleSize {
		w := 2 * math.Cos(math.Pi*float64(i)/float64(uint64(1)<<d.frameBits))
		even, odd := 0.5, 0.5
		for j := 0; j < 10; j += 2 {
			even *= w - points[j]
			odd *= w - points[j+1]
		}
		value := math.Pow(even*even*(2+w)+odd*odd*(2-w), -0.25)
		channel.exponents[i] = value
		channel.maximum = max(channel.maximum, value)
	}
}

func (d *Decoder) readCoefficients(r *bitReader, shape blockShape, channel *channelState, book, gain int) error {
	count := d.lastCoefficient(shape) - d.firstCoefficient()
	for i, band := range shape.high {
		if channel.noisy[i] {
			count -= band.end - band.start
		}
	}
	clear(channel.codes[:count])
	width := 9
	switch {
	case gain < 15:
		width = 13
	case gain < 32:
		width = 12
	case gain < 40:
		width = 11
	case gain < 45:
		width = 10
	}
	codes, symbols := books().coeff[book], books().symbols[book]
	for pos := 0; pos < count; pos++ {
		index := codes.read(r)
		if r.err != nil {
			return r.err
		}
		if index == 1 {
			break
		}
		var symbol coefficient
		if index == 0 {
			symbol.level = r.read(width)
			symbol.skip = r.read(d.frameBits)
		} else {
			symbol = symbols[index]
		}
		pos += symbol.skip
		sign := r.read(1)
		if r.err != nil {
			return r.err
		}
		if pos >= count {
			return malformed("coefficient run exceeds the block")
		}
		if sign == 0 {
			symbol.level = -symbol.level
		}
		channel.codes[pos] = symbol.level
	}
	return nil
}

var noiseValues = func() [8192]float64 {
	var values [8192]float64
	seed := uint32(1)
	for i := range values {
		seed = seed*314159 + 1
		values[i] = float64(int32(seed)) * (math.Sqrt(3) / (1 << 31))
	}
	return values
}()

func (d *Decoder) noise() float64 {
	num := noiseValues[d.noiseAt] * d.noiseGain
	d.noiseAt = (d.noiseAt + 1) % len(noiseValues)
	return num
}

func (d *Decoder) reconstruct(shape blockShape, channel *channelState, gain int) {
	lo, hi := d.firstCoefficient(), d.lastCoefficient(shape)
	exp := func(i int) float64 { return channel.exponents[i*channel.scaleSize/shape.size] }
	normal := 2 / float64(shape.size)
	if d.version == 1 {
		normal = math.Sqrt(normal)
	}
	scale := math.Pow(10, float64(gain)/20) * normal / channel.maximum
	if d.noiseTop == 0 {
		for i := lo; i < hi; i++ {
			channel.spectrum[i] = float64(channel.codes[i-lo]) * exp(i) * scale
		}
		return
	}
	energy := func(b band) float64 {
		var power float64
		for i := b.start; i < b.end; i++ {
			x := exp(i)
			power += x * x
		}
		return power / float64(b.end-b.start)
	}
	highest := 0.0
	for j := len(shape.high) - 1; j >= 0; j-- {
		if channel.noisy[j] {
			highest = energy(shape.high[j])
			break
		}
	}
	for i := range lo {
		channel.spectrum[i] = d.noise() * exp(i) * scale
	}
	at, symbol := lo, 0
	fillCoded := func(end int) {
		for ; at < end; at, symbol = at+1, symbol+1 {
			channel.spectrum[at] = (float64(channel.codes[symbol]) + d.noise()) * exp(at) * scale
		}
	}
	for j, b := range shape.high {
		fillCoded(b.start)
		if !channel.noisy[j] {
			fillCoded(b.end)
			continue
		}
		factor := math.Sqrt(energy(b)/highest) * math.Pow(10, float64(channel.gains[j])/20) *
			normal / (channel.maximum * d.noiseGain)
		for ; at < b.end; at++ {
			channel.spectrum[at] = d.noise() * exp(at) * factor
		}
	}
	fillCoded(hi)
	last := exp(hi-1) * scale
	for ; at < shape.size; at++ {
		channel.spectrum[at] = d.noise() * last
	}
}
