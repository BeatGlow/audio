package aaclc

import "math"

func (d *Decoder) spatialize(left, right *channelStream, mask *[8][64]bool, mode int) {
	window := 0
	for group, windows := range left.info.groups[:left.info.count] {
		for w := window; w < window+windows; w++ {
			for band, coded := range left.bands[group][:left.info.maxSFB] {
				low := w*left.info.size + left.info.offsets[band]
				high := w*left.info.size + left.info.offsets[band+1]
				l := left.spectrum[low:high]
				leftNoise := coded.book == noiseBook
				if leftNoise {
					d.noise(l, int(coded.value))
				}
				if right == nil {
					continue
				}
				r := right.spectrum[low:high]
				other := right.bands[group][band]
				ms := mode == 2 || mode == 1 && mask[group][band]
				switch other.book {
				case noiseBook:
					if leftNoise && ms {
						scale := math.Exp2(float64(other.value-coded.value) / 4)
						for i, sample := range l {
							r[i] = sample * scale
						}
					} else {
						d.noise(r, int(other.value))
					}
				case intensityBack, intensityBook:
					scale := math.Exp2(-float64(other.value) / 4)
					if (other.book == intensityBack) != (mode == 1 && ms) {
						scale = -scale
					}
					for i, sample := range l {
						r[i] = sample * scale
					}
				default:
					if ms && !leftNoise {
						for i, sample := range l {
							l[i], r[i] = sample+r[i], sample-r[i]
						}
					}
				}
			}
		}
		window += windows
	}
}

func (d *Decoder) noise(dst []float64, energy int) {
	var power float64
	for i := range dst {
		// xorshift32 gives signed, uniformly distributed values.
		d.random ^= d.random << 13
		d.random ^= d.random >> 17
		d.random ^= d.random << 5
		sample := float64(int32(d.random)) / (1 << 31)
		dst[i] = sample
		power += sample * sample
	}
	gain := math.Exp2(float64(energy-100)/4) / math.Sqrt(power)
	for i := range dst {
		dst[i] *= gain
	}
}
