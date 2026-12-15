package dsp

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// cascadeFrames is the capacity of the buffer between the two stages.
const cascadeFrames = 1024

// kaiserCascade converts a rate by a ratio of 2 or more in two stages through
// an intermediate rate of one and a half times the lower rate. One stage works
// between the intermediate rate and the lower rate, where it has to cut sharply
// and the frames to compute are the fewest. The other stage works between the
// intermediate rate and the higher rate across a transition of 24 kHz at a
// lower rate of 44.1 kHz, so its kernel is short.
//
// Cascading a polyphase lowpass in this order is the multistage design
// of Crochiere and Rabiner, Multirate Digital Signal Processing, chapter 5:
// the cost of a sharp filter is proportional to the rate at which it
// produces output, and a single stage would run the long filter at the higher
// rate.
type kaiserCascade struct {
	first, second *PlanarResampler
	in, out       uint64
	mid           [][]float64
	midStart      int
	midEnd        int
	// inputs and emitted count frames since the start of the stream.
	inputs, emitted uint64

	dstView, midView, srcView [][]float64
	delay                     int
	offset                    resampleOffset
}

func newKaiserCascade(inputRateHz, outputRateHz, passbandHz, channels int, attenuationDB float64, offset resampleOffset) (*PlanarResampler, error) {
	lower := min(inputRateHz, outputRateHz)
	middle := lower + lower/2
	nyquist := float64(lower) / 2
	passband := float64(passbandHz)
	// The first stage takes the fraction of the offset and the second its
	// whole input frames, in intermediate frames. The intermediate stream
	// then starts at the same time with any whole offset, and the second
	// stage filters the frames before its first output as a single stage
	// filters the input before its own.
	fraction := resampleOffset{num: offset.num, den: offset.den}
	whole, err := wholeOffset(offset.whole, uint64(inputRateHz), uint64(middle))
	if err != nil {
		return nil, err
	}
	var first, second *PlanarResampler
	// The stage with the wide transition is short, so 6 dB more attenuation
	// costs it few taps and leaves the images of the other stage's passband
	// well below the target after both stages add.
	wide := attenuationDB + 6
	if outputRateHz > inputRateHz {
		// The sharp stage comes first. Its images of the passband start at
		// the middle rate less the Nyquist frequency, where the second stage
		// has to attenuate.
		first, err = newKaiserStage(inputRateHz, middle, passband, nyquist, channels, attenuationDB, fraction)
		if err == nil {
			second, err = newKaiserStage(middle, outputRateHz, passband, float64(middle)-nyquist, channels, wide, whole)
		}
	} else {
		// The first stage keeps aliases of everything from the middle rate
		// less the Nyquist frequency out of the final band.
		first, err = newKaiserStage(inputRateHz, middle, passband, float64(middle)-nyquist, channels, wide, fraction)
		if err == nil {
			second, err = newKaiserStage(middle, outputRateHz, passband, nyquist, channels, attenuationDB, whole)
		}
	}
	if err != nil {
		return nil, err
	}
	c := &kaiserCascade{
		first:   first,
		second:  second,
		in:      uint64(inputRateHz),
		out:     uint64(outputRateHz),
		mid:     make([][]float64, channels),
		dstView: make([][]float64, channels),
		midView: make([][]float64, channels),
		srcView: make([][]float64, channels),
	}
	buffer := make([]float64, channels*cascadeFrames)
	for ch := range c.mid {
		c.mid[ch] = buffer[ch*cascadeFrames : (ch+1)*cascadeFrames : (ch+1)*cascadeFrames]
	}
	c.offset = offset
	// The delay of the second stage is in intermediate frames.
	num, den := cascadeDelay(first.delay, second.delay, inputRateHz, middle)
	c.delay = int((num + den/2) / den)
	return &PlanarResampler{cascade: c, delay: c.delay}, nil
}

// wholeOffset converts frames at inputRateHz to an offset at middle Hz:
// frames*middle/inputRateHz in lowest terms.
func wholeOffset(frames, inputRateHz, middle uint64) (resampleOffset, error) {
	hi, lo := bits.Mul64(frames, middle)
	if hi >= inputRateHz {
		return resampleOffset{}, fmt.Errorf("resampling offset of %d frames is too large", frames)
	}
	quotient, remainder := bits.Div64(hi, lo, inputRateHz)
	g := gcd64(remainder, inputRateHz)
	return resampleOffset{whole: quotient, num: remainder / g, den: inputRateHz / g}, nil
}

// cascadeDelay adds the delay of the second stage, in intermediate frames,
// to that of the first, in input frames, and returns the sum as num/den in
// lowest terms: first + second*inputRateHz/middle.
func cascadeDelay(first, second, inputRateHz, middle int) (num, den int64) {
	num = int64(first)*int64(middle) + int64(second)*int64(inputRateHz)
	den = int64(middle)
	g := int64(gcd64(uint64(num), uint64(den)))
	return num / g, den / g
}

// allowed returns the number of output frames a single stage would have made
// from the input consumed so far: those k with offset + k*in/out below the
// count. The stages can run ahead of that by a frame at the end of the
// stream.
func (c *kaiserCascade) allowed() uint64 {
	if c.inputs <= c.offset.whole {
		return 0
	}
	// k*in*den < ((inputs-whole)*den - num)*out, in 128 bits: den and the
	// rates are below 2^32.
	span := c.inputs - c.offset.whole
	hi, lo := bits.Mul64(span, c.offset.den)
	lo, borrow := bits.Sub64(lo, c.offset.num, 0)
	hi -= borrow
	carry, lo := bits.Mul64(lo, c.out)
	hi = hi*c.out + carry
	divisor := c.in * c.offset.den
	if hi >= divisor {
		return math.MaxUint64
	}
	quotient, remainder := bits.Div64(hi, lo, divisor)
	if remainder != 0 {
		quotient++
	}
	return quotient
}

func (c *kaiserCascade) seek(frame int64, seekInput func(int64) error) error {
	var start int64
	err := c.second.SeekFrame(frame, func(middle int64) error {
		return c.first.SeekFrame(middle, func(input int64) error {
			if err := seekInput(input); err != nil {
				return err
			}
			start = input
			return nil
		})
	})
	if err != nil {
		return err
	}
	c.midStart, c.midEnd = 0, 0
	c.inputs, c.emitted = uint64(start), uint64(frame)
	return nil
}

func (c *kaiserCascade) process(dst, src [][]float64) (written, consumed int, err error) {
	channels := len(c.mid)
	if len(dst) != channels || src != nil && len(src) != channels {
		return 0, 0, errors.New("dsp: incorrect number of resampling channels")
	}
	outFrames := len(dst[0])
	var available int
	if src != nil {
		available = len(src[0])
	}
	for ch := 1; ch < channels; ch++ {
		if len(dst[ch]) != outFrames || src != nil && len(src[ch]) != available {
			return 0, 0, errors.New("dsp: ragged resampling buffer")
		}
	}
	rest := c.srcView
	if src == nil {
		rest = nil
	}
	for written < outFrames {
		progress := false
		if allowed := c.allowed(); allowed > c.emitted {
			limit := int(min(uint64(outFrames-written), allowed-c.emitted))
			for ch := range c.dstView {
				c.dstView[ch] = dst[ch][written : written+limit]
				c.midView[ch] = c.mid[ch][c.midStart:c.midEnd]
			}
			w, m, err := c.second.Process(c.dstView, c.midView)
			if err != nil {
				return written, consumed, err
			}
			written += w
			c.emitted += uint64(w)
			c.midStart += m
			progress = w > 0 || m > 0
			if written == outFrames {
				break
			}
		}
		// Refill the middle buffer behind frames the second stage still holds.
		if c.midStart > 0 {
			pending := c.midEnd - c.midStart
			for ch := range c.mid {
				copy(c.mid[ch], c.mid[ch][c.midStart:c.midEnd])
			}
			c.midStart, c.midEnd = 0, pending
		}
		if c.midEnd == len(c.mid[0]) {
			if progress {
				continue
			}
			return written, consumed, errors.New("dsp: resampling cascade buffer is full")
		}
		for ch := range c.dstView {
			c.dstView[ch] = c.mid[ch][c.midEnd:]
			if src != nil {
				rest[ch] = src[ch][consumed:]
			}
		}
		w, n, err := c.first.Process(c.dstView, rest)
		if err != nil {
			return written, consumed, err
		}
		c.midEnd += w
		consumed += n
		c.inputs += uint64(n)
		if !progress && w == 0 && n == 0 {
			break
		}
	}
	return written, consumed, nil
}
