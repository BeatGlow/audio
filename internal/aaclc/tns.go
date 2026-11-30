package aaclc

import "math"

type tnsFilter struct {
	low, high int
	direction int
	lpc       [12]float64
	order     int
}

func (c *channelStream) readTNS(b *bitReader, rateIndex int, reconstruct bool) {
	filterBits, lengthBits, orderBits := 2, 6, 5
	maxOrder, maxBands := 12, longTNSBands[rateIndex]
	if c.info.sequence == eightShort {
		filterBits, lengthBits, orderBits = 1, 4, 3
		maxOrder, maxBands = 7, shortTNSBands[rateIndex]
	}
	last := len(c.info.offsets) - 1
	limit := min(c.info.maxSFB, maxBands)
	for window := range SamplesPerFrame / c.info.size {
		count := b.read(filterBits)
		if count == 0 {
			continue
		}
		resolution := 3 + b.read(1)
		bottom := last
		for i := range count {
			top := bottom
			bottom = max(0, top-b.read(lengthBits))
			order := b.read(orderBits)
			if order == 0 {
				continue
			}
			if order > maxOrder {
				b.err = errInvalidWindow
				return
			}
			direction := 1 - 2*b.read(1)
			width := resolution - b.read(1)
			if !reconstruct {
				b.skip(order * width)
				continue
			}
			filter := &c.tns[window][i]
			filter.low, filter.high = c.info.offsets[min(bottom, limit)], c.info.offsets[min(top, limit)]
			filter.direction = direction
			filter.order = order
			var next [12]float64
			for j := range order {
				value := b.read(width)
				denominator := float64(int(1)<<(resolution-1)) - 0.5
				if value >= 1<<(width-1) {
					value -= 1 << width
					denominator++
				}
				reflection := math.Sin(float64(value) * (math.Pi / 2) / denominator)
				for k := range j {
					next[k] = filter.lpc[k] + reflection*filter.lpc[j-1-k]
				}
				copy(filter.lpc[:j], next[:j])
				filter.lpc[j] = reflection
			}
		}
	}
}

func (c *channelStream) applyTNS() {
	for window, filters := range c.tns[:SamplesPerFrame/c.info.size] {
		for _, filter := range filters {
			if filter.order == 0 || filter.high <= filter.low {
				continue
			}
			start := filter.low
			if filter.direction < 0 {
				start = filter.high - 1
			}
			start += window * c.info.size
			for i := range filter.high - filter.low {
				at := start + i*filter.direction
				value := c.spectrum[at]
				for j := 1; j <= min(i, filter.order); j++ {
					value -= filter.lpc[j-1] * c.spectrum[at-j*filter.direction]
				}
				c.spectrum[at] = value
			}
		}
	}
}
