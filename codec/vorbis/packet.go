package vorbis

import (
	"math"
	"math/bits"

	"github.com/BeatGlow/audio/dsp/fourier"
)

// The pre- and post-rotations make FFT bin k evaluate the MDCT cosine at
// (n + 1/2 + N/4)(k + 1/2) * 2*pi/N. The input also carries the Vorbis
// analysis window. Vorbis uses the same window again during synthesis.
var analysisWindow, mdctRotation = func() ([blockSize]complex128, [blockHop]complex128) {
	var window [blockSize]complex128
	var rotation [blockHop]complex128
	for n := range window {
		sine := math.Sin(math.Pi * (float64(n) + 0.5) / blockSize)
		gain := math.Sin(math.Pi / 2 * sine * sine)
		s, c := math.Sincos(-math.Pi * float64(n) / blockSize)
		window[n] = complex(gain*c, gain*s)
	}
	for k := range rotation {
		phase := -2 * math.Pi / blockSize * (0.5 + blockSize/4) * (float64(k) + 0.5)
		s, c := math.Sincos(phase)
		rotation[k] = complex(c, s) * (4.0 / blockSize)
	}
	return window, rotation
}()

// The floor 1 table in Vorbis I section 10.1 spans 140 dB in 256 steps,
// with index 255 at unity. Store reciprocals for residue quantization.
const floorLogStep = 7 * math.Ln10 / 256

var floorInverse = func() [256]float64 {
	var table [256]float64
	for i := range table {
		table[i] = math.Exp(float64(len(table)-1-i) * floorLogStep)
	}
	return table
}()

type packetEncoder struct {
	channels []channelSpectrum
	input    [blockSize]complex128
	spectrum [blockHop]float64
	bits     packetBits
	target   float64 // Desired peak magnitude in the quantized residue.
}

type channelSpectrum struct {
	present bool
	floor   [len(floorBins)]uint8 // Two endpoints followed by wrapped post differences.
	residue [blockHop]uint16
	active  [blockHop / residueSize]bool
}

func (e *packetEncoder) encode(pcm [][blockSize]float32) []byte {
	e.bits = packetBits{data: e.bits.data[:0]}
	e.bits.write(0, 1) // Audio packet. The only mode uses zero mode bits.
	for ch := range pcm {
		bins := &e.channels[ch]
		e.quantize(&pcm[ch], bins)
		if !bins.present {
			e.bits.write(0, 1)
			continue
		}
		e.bits.write(1, 1)
		e.bits.write(uint32(bins.floor[0]), 8)
		e.bits.write(uint32(bins.floor[1]), 8)
		for _, post := range bins.floor[2:] {
			e.bits.write(uint32(bits.Reverse8(post)), 8)
		}
	}
	// Residue type 1, pass zero. The class book carries one classification
	// per codeword, so each partition's channel classes precede its samples.
	for part := range blockHop / residueSize {
		for ch := range e.channels {
			bins := &e.channels[ch]
			if !bins.present {
				continue
			}
			var class uint32
			if bins.active[part] {
				class = 1
			}
			e.bits.write(class, 1)
		}
		for ch := range e.channels {
			bins := &e.channels[ch]
			if !bins.present || !bins.active[part] {
				continue
			}
			start := part * residueSize
			for _, symbol := range bins.residue[start : start+residueSize] {
				code := residueBookCodes[symbol]
				e.bits.write(code.value, code.width)
			}
		}
	}
	return e.bits.data
}

func (e *packetEncoder) quantize(pcm *[blockSize]float32, dst *channelSpectrum) {
	var nonzero bool
	for i, sample := range pcm {
		e.input[i] = complex(float64(sample), 0) * analysisWindow[i]
		nonzero = nonzero || sample != 0
	}
	if !nonzero {
		dst.present = false
		return
	}

	frequency := fourier.FFT(e.input[:])
	for k, rotation := range mdctRotation {
		e.spectrum[k] = real(frequency[k] * rotation)
	}
	var peaks [len(floorBins) - 1]float64
	var peak float64
	for band := range peaks {
		for _, value := range e.spectrum[floorBins[band]:floorBins[band+1]] {
			peaks[band] = max(peaks[band], math.Abs(value))
		}
		peak = max(peak, peaks[band])
	}
	dst.present = peak*floorInverse[0] >= 0.5
	if !dst.present {
		return
	}

	// Size each segment's floor from its loudest bin. Post heights bound
	// both neighboring segments so the coded peaks fit the residue range.
	var heights [len(floorBins)]int
	for band, peak := range peaks {
		if peak == 0 {
			continue
		}
		height := int(math.Ceil(255 + math.Log(peak/e.target)/floorLogStep))
		heights[band] = max(heights[band], height)
		heights[band+1] = max(heights[band+1], height)
	}
	dst.setFloor(&heights, &e.spectrum)
}

func (dst *channelSpectrum) setFloor(heights *[len(floorBins)]int, spectrum *[blockHop]float64) {
	last := len(floorBins) - 1
	dst.floor[0], dst.floor[1] = uint8(heights[0]), uint8(heights[last])
	var active [len(floorBins)]bool
	active[0], active[last] = true, true
	for i := 1; i < last; i++ {
		// Interior posts are sent in ascending order. The nearest earlier
		// posts on either side are the previous post and the right endpoint.
		predicted := interpolateFloor(i-1, last, heights, floorBins[i])
		difference := floorDifference(heights[i], predicted)
		dst.floor[i+1] = uint8(difference)
		if difference != 0 {
			active[i-1], active[i] = true, true
		}
	}

	// Floor 1 omits zero-difference posts unless a later nonzero post used
	// them. Quantize against the same curve the decoder actually renders.
	clear(dst.active[:])
	left := 0
	for right := 1; right <= last; right++ {
		if !active[right] {
			continue
		}
		for x := floorBins[left]; x < floorBins[right]; x++ {
			height := interpolateFloor(left, right, heights, x)
			value := int(math.Round(spectrum[x] * floorInverse[height]))
			value = min(max(value, -residueLimit), residueLimit-1)
			symbol := 2 * value
			if value < 0 {
				symbol = -symbol - 1
			}
			dst.residue[x] = uint16(symbol)
			dst.active[x/residueSize] = dst.active[x/residueSize] || symbol != 0
		}
		left = right
	}
}

func interpolateFloor(left, right int, heights *[len(floorBins)]int, x int) int {
	// With division rounded toward zero, this equals both render_point
	// and the per-bin render_line in Vorbis I section 9.2.
	return heights[left] +
		(heights[right]-heights[left])*(x-floorBins[left])/(floorBins[right]-floorBins[left])
}

func floorDifference(height, predicted int) int {
	// Invert floor 1 amplitude synthesis. Small differences alternate
	// below and above the prediction. Once one side runs out of room,
	// the remaining codes continue on the other side.
	delta := height - predicted
	if delta > 0 && delta >= predicted {
		return height
	}
	if delta < 0 {
		distance, highRoom := -delta, 256-predicted
		if distance > highRoom {
			return distance + highRoom - 1
		}
		return 2*distance - 1
	}
	return 2 * delta
}
