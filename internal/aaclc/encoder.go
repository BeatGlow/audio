package aaclc

import (
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
)

const (
	encoderBands  = 64 // Width of max_sfb in a long window.
	spectralScale = 1 << 16
	maxAACGain    = 255
)

var quantizerSteps = func() (steps [maxAACGain + 1]float64) {
	for gain := range steps {
		steps[gain] = math.Exp2(float64(100-gain) * (3.0 / 16))
	}
	return steps
}()

// Encoder produces AAC-LC raw data blocks with 1024-sample long sine windows.
// Its packet buffer and overlap are owned by the encoder.
type Encoder struct {
	rateIndex int
	bitBudget int
	bands     []int
	channels  []encodeChannel
	window    []float64
	transform *mdct
	time      [2 * SamplesPerFrame]float64
	spectrum  [SamplesPerFrame]float64
	packet    []byte
}

type encodeChannel struct {
	previous  [SamplesPerFrame]float32
	active    bool
	signed    [SamplesPerFrame]bool
	magnitude [SamplesPerFrame]float64
	quantized [SamplesPerFrame]int
	adjust    [encoderBands]int
	peaks     [encoderBands]float64
	gains     [encoderBands]int
	books     [encoderBands]int
	global    int
	maxSFB    int
}

// NewEncoder opens a mono or stereo MPEG-4 AAC-LC stream.
func NewEncoder(rate, channels, bitrateKbps int) (*Encoder, error) {
	index := slices.Index(sampleRates[:], rate)
	if index < 0 || channels < 1 || channels > 2 {
		return nil, fmt.Errorf("%w: unsupported AAC-LC rate %d or channel count %d", audio.ErrFormat, rate, channels)
	}
	// ISO/IEC 14496-3, 4.5.3.1 allows up to 6144 bits per channel per AU.
	maximum := 6144 * channels * rate / SamplesPerFrame / 1000
	if bitrateKbps == 0 {
		bitrateKbps = min(96*channels, maximum)
	}
	if bitrateKbps < 16*channels || bitrateKbps > maximum {
		return nil, fmt.Errorf("%w: AAC-LC bitrate must be %d to %d kb/s at %d Hz",
			audio.ErrUnsupportedEncodeOption, 16*channels, maximum, rate)
	}

	packetBudget := bitrateKbps * 1000 * SamplesPerFrame / rate / 8 * 8
	// Element ID, tag, optional common_window flag, END and each channel's
	// global_gain, long ics_info and pulse/TNS/gain-control flags.
	overhead := 10 + (channels - 1) + channels*22
	bands := longBands(index)
	// At low rates trade the highest bands for more resolution below them.
	hz := min(20000, 300*bitrateKbps/channels)
	last := 1
	for last < len(bands)-1 && bands[last]*rate < hz*2*SamplesPerFrame {
		last++
	}
	return &Encoder{
		rateIndex: index,
		bitBudget: (packetBudget - overhead) / channels,
		bands:     bands[:last+1],
		channels:  make([]encodeChannel, channels),
		window:    sineWindow(SamplesPerFrame),
		transform: newMDCT(SamplesPerFrame),
		packet:    make([]byte, 0, packetBudget/8),
	}, nil
}

// SampleRateIndex is the AAC sampling_frequency_index.
func (e *Encoder) SampleRateIndex() int { return e.rateIndex }

// Config returns the MPEG-4 AudioSpecificConfig for this stream.
func (e *Encoder) Config() []byte {
	const audioObjectType = 2
	return []byte{
		byte(audioObjectType<<3 | e.rateIndex>>1),
		byte((e.rateIndex&1)<<7 | len(e.channels)<<3),
	}
}

// Encode accepts exactly one frame of PCM in stream channel order. The first
// access unit contains 1024 priming samples. Submit a silent frame after the
// last PCM block to drain the overlap. The result lasts until the next call.
func (e *Encoder) Encode(pcm audio.Buffer[float32]) []byte {
	out := encoderBits{data: e.packet[:0]}
	if len(e.channels) == 1 {
		out.put(0, 3) // ID_SCE.
		out.put(0, 4) // element_instance_tag.
	} else {
		out.put(1, 3) // ID_CPE.
		out.put(0, 5) // element_instance_tag and common_window.
	}
	for i, samples := range pcm {
		ch := &e.channels[i]
		active := slices.ContainsFunc(samples, func(sample float32) bool { return sample != 0 })
		if !ch.active && !active {
			// A zero input and zero overlap produce an empty spectrum.
			ch.global, ch.maxSFB = 0, 0
			ch.write(&out, e.bands)
			continue
		}
		ch.active = active
		for n, weight := range e.window {
			e.time[n] = float64(ch.previous[n]) * weight
			e.time[SamplesPerFrame+n] = float64(samples[n]) * e.window[SamplesPerFrame-1-n]
		}
		copy(ch.previous[:], samples)
		e.transform.forward(e.spectrum[:], e.time[:])
		minimumGain := ch.prepare(e.bands, e.spectrum[:])

		// Choose a quantization offset that fits this channel's packet budget.
		low, high := minimumGain, maxAACGain
		lastFit := -1
		for low < high {
			gain := (low + high) / 2
			if ch.quantize(e.bands, gain, e.bitBudget) > e.bitBudget {
				low = gain + 1
				lastFit = -1
			} else {
				high = gain
				lastFit = gain
			}
		}
		if lastFit != low {
			// A rejected trial may have left only part of the spectrum ready.
			ch.quantize(e.bands, low, math.MaxInt)
		}
		ch.write(&out, e.bands)
	}
	out.put(7, 3) // ID_END. The trailing bits in the last byte are zero.
	e.packet = out.data
	return e.packet
}

func (ch *encodeChannel) prepare(bands []int, spectrum []float64) int {
	var energy float64
	for i, sample := range spectrum[:bands[len(bands)-1]] {
		// Convert from normalized PCM to the AAC synthesis scale.
		sample *= spectralScale
		ch.signed[i] = sample < 0
		// Multiply the square and fourth roots to raise the magnitude to 3/4.
		root := math.Sqrt(math.Abs(sample))
		ch.magnitude[i] = root * math.Sqrt(root)
		energy += sample * sample
	}
	// Relative band energy sets the noise allocation, with a gentle slope
	// toward coarser quantization at the top of the coded spectrum.
	average := energy / float64(bands[len(bands)-1])
	minimumGain := 0
	for i, end := range bands[1:] {
		start := bands[i]
		var power, peak float64
		for _, sample := range spectrum[start:end] {
			power += sample * sample
		}
		for _, magnitude := range ch.magnitude[start:end] {
			peak = max(peak, magnitude)
		}
		power *= spectralScale * spectralScale / float64(end-start)
		adjust := -15
		if power > 0 {
			adjust = int(math.Round(math.Log2(power / average)))
		}
		ch.adjust[i] = min(15, max(-15, adjust)) + i*6/(len(bands)-1)
		ch.peaks[i] = peak
		if peak > 0 {
			floor := 100 + int(math.Ceil(math.Log2(peak/8191)*(16.0/3)))
			minimumGain = max(minimumGain, floor-ch.adjust[i])
		}
	}
	return minimumGain
}

func (ch *encodeChannel) quantize(bands []int, baseGain, budget int) int {
	ch.maxSFB = 0
	ch.global = 0
	bitCount := 0
	previousGain := -1
	for i, end := range bands[1:] {
		start := bands[i]
		gain := min(maxAACGain, max(0, baseGain+ch.adjust[i]))
		ch.gains[i] = gain
		step := quantizerSteps[gain]
		// Magnitude quantization is monotone. The prepared band peak
		// determines the largest quantized value without visiting every line.
		peak := quantizeMagnitude(ch.peaks[i], step)
		if peak == 0 {
			ch.books[i] = 0
			continue
		}
		for j := start; j < end; j++ {
			q := quantizeMagnitude(ch.magnitude[j], step)
			if ch.signed[j] {
				q = -q
			}
			ch.quantized[j] = q
		}
		ch.maxSFB = i + 1
		book, cost := bestEncoderBook(ch.quantized[start:end], peak)
		ch.books[i] = book
		if previousGain < 0 {
			ch.global = gain
			previousGain = gain
		}
		_, scaleBits := scaleFactorCode(gain - previousGain)
		previousGain = gain
		bitCount += cost + scaleBits
		// Any remaining spectrum and section headers only increase the cost.
		if bitCount > budget {
			return bitCount
		}
	}
	for start := 0; start < ch.maxSFB; {
		end := ch.sectionEnd(start)
		bitCount += 4 + 5*((end-start)/31+1)
		start = end
	}
	return bitCount
}

// This inverts the 4/3-power dequantizer of ISO/IEC 14496-3, 4.6.1.
// Escaped magnitudes must fit the specified range.
func quantizeMagnitude(magnitude, step float64) int {
	return int(min(8191, magnitude*step+0.5))
}

func (ch *encodeChannel) sectionEnd(start int) int {
	end := start + 1
	for end < ch.maxSFB && ch.books[end] == ch.books[start] {
		end++
	}
	return end
}

func (ch *encodeChannel) write(w *encoderBits, bands []int) {
	w.put(uint32(ch.global), 8)
	w.put(0, 4) // reserved_bit, ONLY_LONG_SEQUENCE and sine window shape.
	w.put(uint32(ch.maxSFB), 6)
	w.put(0, 1) // predictor_data_present.
	for start := 0; start < ch.maxSFB; {
		end := ch.sectionEnd(start)
		w.put(uint32(ch.books[start]), 4)
		count := end - start
		for count >= 31 {
			w.put(31, 5)
			count -= 31
		}
		w.put(uint32(count), 5)
		start = end
	}
	previousGain := ch.global
	for band, book := range ch.books[:ch.maxSFB] {
		if book == 0 {
			continue
		}
		gain := ch.gains[band]
		word, bits := scaleFactorCode(gain - previousGain)
		w.put(word, bits)
		previousGain = gain
	}
	w.put(0, 3) // No pulse, TNS or gain control.
	for band, book := range ch.books[:ch.maxSFB] {
		if book != 0 {
			encodeTuples(w, book, ch.quantized[bands[band]:bands[band+1]])
		}
	}
}
