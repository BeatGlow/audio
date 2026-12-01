// Package wma decodes Windows Media Audio 1 and 2 packets to BeatGlow PCM.
package wma

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/fourier"
)

// CodecName is the canonical name for WMA audio.
const CodecName = "WMA"

const (
	usesVLC       = 1
	usesReservoir = 2
	variableBlock = 4
)

type band struct {
	start int
	end   int
}

type blockShape struct {
	size     int
	bands    []band
	high     []band
	window   []float32
	rotation []complex128
	phase    []complex128
}

type channelState struct {
	exponents []float64
	scaleSize int
	maximum   float64
	codes     []int
	noisy     []bool
	gains     []int
	spectrum  []float64
	overlap   []float32
}

// Decoder accepts one complete WMA superframe at a time.
type Decoder struct {
	format     audio.Format
	version    int
	frameBits  int
	align      int
	flags      uint16
	offsetBits int
	bookPair   int
	noiseTop   float64
	noiseGain  float64
	noiseAt    int
	carry      carryBits

	shapes                    []blockShape
	selector                  int
	prior, current, following int
	resetWindow               bool
	channels                  []channelState
	pcm                       audio.Buffer[float32]
	phase                     []complex128
	seen                      bool
	flushed                   bool
}

func malformed(message string, args ...any) error {
	return fmt.Errorf("WMA: "+message, args...)
}

func unsupported(message string, args ...any) error {
	return fmt.Errorf("%w: WMA: %s", audio.ErrUnsupportedFormat, fmt.Sprintf(message, args...))
}

// Open configures a decoder from a WAVEFORMATEX and its codec-specific bytes.
func Open(config []byte) (*Decoder, error) {
	if len(config) < 18 {
		return nil, io.ErrUnexpectedEOF
	}
	le := binary.LittleEndian
	version := int(le.Uint16(config)) - 0x015f
	channels := int(le.Uint16(config[2:]))
	rate := le.Uint32(config[4:])
	byteRate := le.Uint32(config[8:])
	align := int(le.Uint16(config[12:]))
	if (version != 1 && version != 2) || channels < 1 || channels > 2 ||
		rate < 8000 || rate > 48000 {
		return nil, unsupported("format 0x%04x at %d Hz with %d channels", le.Uint16(config), rate, channels)
	}
	if align == 0 || byteRate == 0 {
		return nil, malformed("invalid WAVEFORMATEX byte rate or block alignment")
	}
	extra := int(le.Uint16(config[16:]))
	if extra > len(config)-18 {
		return nil, io.ErrUnexpectedEOF
	}
	var flags uint16
	if extra >= 2+2*version {
		flags = le.Uint16(config[18+2*version:])
		if version == 2 && flags == 0x000d {
			flags &^= variableBlock
		}
	}
	if version == 1 && flags&variableBlock != 0 {
		return nil, unsupported("variable block lengths in version 1")
	}

	frameBits := 11
	switch {
	case rate <= 16000:
		frameBits = 9
	case rate <= 22050 || version == 1 && rate <= 32000:
		frameBits = 10
	}
	n := 1 << frameBits
	baseRate := float64(byteRate) * 8 / (float64(rate) * float64(channels))
	stereoRate := baseRate
	if channels == 2 {
		stereoRate *= 1.6
	}
	pair := 2
	if rate >= 32000 {
		switch {
		case stereoRate < 0.72:
			pair = 0
		case stereoRate < 1.16:
			pair = 1
		}
	}
	shapeCount := 1
	if flags&variableBlock != 0 {
		shorter := int(flags>>3&3) + 1
		if uint64(byteRate)*8 >= uint64(32000*channels) {
			shorter += 2
		}
		shapeCount += min(shorter, frameBits-7)
	}
	offsetBits := bits.Len64(uint64(math.Round(baseRate*float64(n)/8))) + 4
	if flags&usesReservoir != 0 && offsetBits > 27 {
		return nil, unsupported("bit reservoir offset width %d", offsetBits)
	}

	d := &Decoder{
		format: audio.Format{
			RateHz: int(rate), Layout: audio.LayoutFromMask(channels, 0),
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		},
		version: version, flags: flags, align: align, frameBits: frameBits,
		offsetBits: offsetBits, bookPair: pair,
		noiseTop:  noiseBoundary(version, int(rate), baseRate, stereoRate),
		noiseGain: 0.04,
		shapes:    make([]blockShape, shapeCount), selector: bits.Len(uint(shapeCount - 1)),
		resetWindow: true, channels: make([]channelState, channels),
		pcm: make(audio.Buffer[float32], channels), phase: make([]complex128, 2*n),
	}
	if flags&usesVLC != 0 {
		d.noiseGain = 0.02
	}
	for i := range d.shapes {
		d.shapes[i] = d.makeShape(i)
	}
	for i := range d.channels {
		d.channels[i] = channelState{
			exponents: make([]float64, n), codes: make([]int, n),
			spectrum: make([]float64, n), overlap: make([]float32, 2*n),
			noisy: make([]bool, 25), gains: make([]int, 25),
		}
	}
	return d, nil
}

// PCMFormat describes the native decoded stream.
func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

// SkipBlock is available for independent, fixed-length frames without noise
// substitution. Decode a full block after skipping to seed transform overlap.
func (d *Decoder) SkipBlock(data []byte) (int, bool) {
	if len(data) != d.align || d.flags&(usesReservoir|variableBlock) != 0 || d.noiseTop != 0 {
		return 0, false
	}
	if !d.seen {
		d.seen = true
		return 0, true
	}
	return 1 << d.frameBits, true
}

// Decode decodes one ASF media object and emits every complete PCM frame.
// The planes are borrowed for the duration of the callback.
func (d *Decoder) Decode(data []byte, emit func(audio.Buffer[float32]) error) error {
	if len(data) != d.align {
		return malformed("superframe has %d bytes, expected %d", len(data), d.align)
	}
	r := packetBits(data)
	if d.flags&usesReservoir == 0 {
		return d.decodeFrame(&r, emit)
	}

	r.read(4)
	frames := r.read(4)
	offset := r.read(d.offsetBits)
	if r.err != nil || offset > r.end-r.pos {
		return io.ErrUnexpectedEOF
	}
	if d.carry.size != 0 {
		if frames == 0 {
			return d.carry.append(&r, r.end-r.pos)
		}
		if err := d.carry.append(&r, offset); err != nil {
			return err
		}
		joined := bitReader{data: d.carry.data, end: d.carry.size}
		if err := d.decodeFrame(&joined, emit); err != nil {
			return err
		}
		d.carry.clear()
	} else {
		if frames == 0 {
			return malformed("continuation without a preceding superframe")
		}
		r.pos += offset
	}
	d.resetWindow = true
	for i := 1; i < frames; i++ {
		if err := d.decodeFrame(&r, emit); err != nil {
			return err
		}
	}
	return d.carry.append(&r, r.end-r.pos)
}

// Drain emits the last completed overlap. The final bit reservoir fragment
// carries no complete frame.
func (d *Decoder) Drain(emit func(audio.Buffer[float32]) error) error {
	if !d.seen || d.flushed {
		return nil
	}
	d.flushed = true
	return d.emit(emit)
}

func (d *Decoder) decodeFrame(r *bitReader, emit func(audio.Buffer[float32]) error) error {
	n := 1 << d.frameBits
	for pos := 0; pos < n; {
		if err := d.readWindowSizes(r); err != nil {
			return err
		}
		shape := d.shapes[d.current]
		if shape.size > n-pos {
			return malformed("block lengths exceed the frame size")
		}
		if err := d.decodeBlock(r, shape, pos); err != nil {
			return err
		}
		pos += shape.size
	}
	// The first overlap is transform priming. Sustained audio starts when a
	// second block can complete the first half of the accumulator.
	if !d.seen {
		d.seen = true
		d.roll()
		return nil
	}
	return d.emit(emit)
}

func (d *Decoder) emit(emit func(audio.Buffer[float32]) error) error {
	n := 1 << d.frameBits
	for i, channel := range d.channels {
		d.pcm[i] = channel.overlap[:n:n]
	}
	err := emit(d.pcm)
	d.roll()
	return err
}

func (d *Decoder) roll() {
	n := 1 << d.frameBits
	for _, channel := range d.channels {
		copy(channel.overlap[:n], channel.overlap[n:])
		clear(channel.overlap[n:])
	}
}

func (d *Decoder) readWindowSizes(r *bitReader) error {
	if d.selector == 0 {
		return nil
	}
	if d.resetWindow {
		d.prior = r.read(d.selector)
		d.current = r.read(d.selector)
		d.resetWindow = false
	} else {
		d.prior, d.current = d.current, d.following
	}
	d.following = r.read(d.selector)
	if max(d.prior, d.current, d.following) >= len(d.shapes) {
		return malformed("invalid window size selector")
	}
	return r.err
}

func (d *Decoder) decodeBlock(r *bitReader, shape blockShape, pos int) error {
	midSide := len(d.channels) == 2 && r.read(1) != 0
	var coded [2]bool
	for c := range d.channels {
		coded[c] = r.read(1) != 0
		clear(d.channels[c].spectrum[:shape.size])
	}
	if !coded[0] && !coded[1] {
		if r.err != nil {
			return r.err
		}
		d.synthesize(shape, pos)
		return nil
	}
	total := 1
	for {
		part := r.read(7)
		total += part
		if total > 512 {
			return malformed("block gain exceeds 512")
		}
		if part != 127 {
			break
		}
	}
	d.readNoise(r, shape, coded)
	if err := d.readExponents(r, shape, coded); err != nil {
		return err
	}
	for i := range d.channels {
		if coded[i] {
			book := 2 * d.bookPair
			if midSide && i == 1 {
				book++
			}
			if err := d.readCoefficients(r, shape, &d.channels[i], book, total); err != nil {
				return err
			}
			d.reconstruct(shape, &d.channels[i], total)
		}
		if d.version == 1 && len(d.channels) == 2 {
			r.align()
		}
	}
	if r.err != nil {
		return r.err
	}
	if midSide {
		left, right := d.channels[0].spectrum, d.channels[1].spectrum
		for i := range shape.size {
			left[i], right[i] = left[i]+right[i], left[i]-right[i]
		}
	}
	d.synthesize(shape, pos)
	return nil
}

func (d *Decoder) synthesize(shape blockShape, pos int) {
	previous, next := d.shapes[d.prior], d.shapes[d.following]
	n := shape.size
	at := (1<<d.frameBits-n)/2 + pos
	input := d.phase[:2*n]
	left, right := min(n, previous.size), min(n, next.size)
	leftEdge, rightEdge := (n-left)/2, (n-right)/2
	leftWindow, rightWindow := shape.window, shape.window
	if previous.size < n {
		leftWindow = previous.window
	}
	if next.size < n {
		rightWindow = next.window
	}
	for _, channel := range d.channels {
		clear(input[n:])
		for k, value := range channel.spectrum[:n] {
			input[k] = complex(value, 0) * shape.rotation[k]
		}
		transformed := fourier.FFT(input)
		for i := leftEdge; i < leftEdge+left; i++ {
			sample := timeSample(transformed, shape.phase, i)
			channel.overlap[at+i] += sample * leftWindow[i-leftEdge]
		}
		for i := leftEdge + left; i < n; i++ {
			channel.overlap[at+i] = timeSample(transformed, shape.phase, i)
		}
		for i := range rightEdge {
			channel.overlap[at+n+i] = timeSample(transformed, shape.phase, n+i)
		}
		for i := rightEdge; i < rightEdge+right; i++ {
			sample := timeSample(transformed, shape.phase, n+i)
			channel.overlap[at+n+i] = sample * rightWindow[right-1-i+rightEdge]
		}
		clear(channel.overlap[at+n+rightEdge+right : at+2*n])
	}
}

// Evaluate the centered inverse MDCT cosine sum from the forward DFT.
func timeSample(transformed, phase []complex128, i int) float32 {
	index := i + len(transformed)/4
	return float32(real(transformed[index%len(transformed)]*phase[i]) * (-1.0 / 32768))
}
