// Package wave decodes WAVE audio in RIFF, RF64, and BW64 containers.
package wave

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

const (
	headerBufferSize = 4 << 10
	blockSize        = 32 << 10
)

// Decoder reads WAVE PCM in a single pass. Use it from one goroutine at a time.
type Decoder struct {
	ctx       context.Context
	reader    *bufio.Reader
	format    streamFormat
	remaining int64
}

// Open reads WAVE metadata and stops at the audio data. The caller owns r
// and must keep it open until decoding finishes.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("nil WAVE reader")
	}
	input := &contextReader{ctx: ctx, reader: r}
	stream := bufio.NewReaderSize(input, headerBufferSize)
	format, remaining, err := readHeader(stream)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	if remaining >= 0 && remaining%int64(format.frameSize) != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return &Decoder{ctx: ctx, reader: stream, format: format, remaining: remaining}, nil
}

// Format reports the channel count and the decoded sample depth. IEEE float
// converts to signed 32-bit PCM. G.711 expands to signed 16-bit PCM.
func (d *Decoder) Format() (channels, bitsPerSample int) {
	depth := d.format.bits
	switch d.format.tag {
	case floatTag:
		depth = 32
	case aLawTag, muLawTag:
		depth = 16
	}
	return d.format.channels, depth
}

// SampleRate reports the sample rate in Hz.
func (d *Decoder) SampleRate() int { return d.format.sampleRate }

// ChannelMask reports the WAVEFORMATEXTENSIBLE speaker mask, or zero when
// unspecified. Channel slices arrive in increasing speaker-bit order.
func (d *Decoder) ChannelMask() uint32 { return d.format.channelMask }

// FloatPCM reports whether the source stores IEEE floating-point samples.
func (d *Decoder) FloatPCM() bool { return d.format.tag == floatTag }

// Decode calls consume synchronously for each block of signed PCM. Slices are
// read-only and valid only during the call. Floating-point samples outside
// [-1, 1] saturate, and NaN maps to zero.
func (d *Decoder) Decode(consume func(channels [][]int32)) error {
	f := d.format
	capacity := blockSize / f.frameSize
	samples := make([]int32, capacity*f.channels)
	var planes [maxChannels][]int32
	return d.readBlocks(func(src []byte, frames int) {
		block := channelBlock(planes[:f.channels], samples, frames, capacity)
		if f.tag == pcmTag && f.bits == 16 && f.channels == 2 {
			stereo16(block[0], block[1], src)
		} else {
			d.unpack(block, src)
		}
		consume(block)
	})
}

// DecodeFloat calls consume synchronously with IEEE float samples before
// saturation. Use it for floating-point sources when levels outside [-1, 1]
// must reach a mixer unchanged. Float64 input is narrowed to float32.
// The slices are read-only and valid only during the call.
func (d *Decoder) DecodeFloat(consume func(channels [][]float32)) error {
	if !d.FloatPCM() {
		return ErrUnsupported
	}
	f := d.format
	width := f.bits / 8
	capacity := blockSize / f.frameSize
	samples := make([]float32, capacity*f.channels)
	var planes [maxChannels][]float32
	return d.readBlocks(func(src []byte, frames int) {
		block := channelBlock(planes[:f.channels], samples, frames, capacity)
		if width == 4 {
			for ch, dst := range block {
				for i := range dst {
					offset := ch*width + i*f.frameSize
					dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(src[offset:]))
				}
			}
		} else {
			for ch, dst := range block {
				for i := range dst {
					offset := ch*width + i*f.frameSize
					dst[i] = float32(math.Float64frombits(binary.LittleEndian.Uint64(src[offset:])))
				}
			}
		}
		consume(block)
	})
}

func channelBlock[T int32 | float32](planes [][]T, samples []T, frames, capacity int) [][]T {
	for ch := range planes {
		start := ch * capacity
		planes[ch] = samples[start : start+frames : start+frames]
	}
	return planes
}

func (d *Decoder) readBlocks(consume func([]byte, int)) error {
	stride := d.format.frameSize
	var buffer [blockSize]byte
	blockBytes := len(buffer)
	if d.format.bits == 24 {
		// Reserve one byte for the last overlapping 24-bit sample load.
		blockBytes--
	}
	block := buffer[:blockBytes/stride*stride]
	for d.remaining != 0 {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		target := block
		if d.remaining > 0 {
			target = target[:min(d.remaining, int64(len(target)))]
		}
		n, err := io.ReadFull(d.reader, target)
		if ctxErr := d.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.remaining > 0 {
			if errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			if err != nil {
				return err
			}
			d.remaining -= int64(n)
		} else if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}
		if n%stride != 0 {
			return io.ErrUnexpectedEOF
		}
		if n != 0 {
			consume(target[:n], n/stride)
		}
		if err != nil {
			break
		}
	}
	return d.ctx.Err()
}

func (d *Decoder) unpack(block [][]int32, src []byte) {
	format := d.format
	width := format.bits / 8
	for ch, dst := range block {
		input := src[ch*width:]
		switch format.tag {
		case pcmTag:
			unpackPCM(dst, input, format.frameSize, width)
		case floatTag:
			unpackSignedFloat(dst, input, format.frameSize, width)
		case aLawTag:
			unpackCompanded(dst, input, format.frameSize, &aLawTable)
		case muLawTag:
			unpackCompanded(dst, input, format.frameSize, &muLawTable)
		}
	}
}

func unpackPCM(dst []int32, src []byte, stride, width int) {
	switch width {
	case 1:
		for i := range dst {
			dst[i] = int32(src[i*stride]) - 128
		}
	case 2:
		for i := range dst {
			dst[i] = int32(int16(binary.LittleEndian.Uint16(src[i*stride:]))) // #nosec G115 -- signed PCM bit pattern.
		}
	case 3:
		src = src[:len(src)+1]
		for i := range dst {
			word := binary.LittleEndian.Uint32(src[i*stride:])
			dst[i] = int32(word<<8) >> 8 // #nosec G115 -- sign-extend the 24-bit PCM bit pattern.
		}
	default:
		for i := range dst {
			dst[i] = int32(binary.LittleEndian.Uint32(src[i*stride:])) // #nosec G115 -- signed PCM bit pattern.
		}
	}
}

func unpackSignedFloat(dst []int32, src []byte, stride, width int) {
	if width == 4 {
		for i := range dst {
			value := math.Float32frombits(binary.LittleEndian.Uint32(src[i*stride:]))
			dst[i] = signedFloat(float64(value))
		}
		return
	}
	for i := range dst {
		value := math.Float64frombits(binary.LittleEndian.Uint64(src[i*stride:]))
		dst[i] = signedFloat(value)
	}
}

func unpackCompanded(dst []int32, src []byte, stride int, table *[256]int16) {
	for i := range dst {
		dst[i] = int32(table[src[i*stride]])
	}
}

func stereo16(left, right []int32, src []byte) {
	right = right[:len(left)]
	for i := range left {
		pair := binary.LittleEndian.Uint32(src)
		src = src[4:]
		left[i] = int32(int16(pair)) // #nosec G115 -- low 16 bits, signed left PCM.
		right[i] = int32(pair) >> 16 // #nosec G115 -- high 16 bits, signed right PCM.
	}
}

func signedFloat(value float64) int32 {
	value = math.Round(value * (1 << 31))
	switch {
	case math.IsNaN(value):
		return 0
	case value >= math.MaxInt32:
		return math.MaxInt32
	case value <= math.MinInt32:
		return math.MinInt32
	}
	return int32(value)
}

type contextReader struct {
	ctx       context.Context
	reader    io.Reader
	emptyRead int
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	if n != 0 || err != nil {
		r.emptyRead = 0
	} else {
		r.emptyRead++
		if r.emptyRead >= 100 {
			return 0, io.ErrNoProgress
		}
	}
	return n, err
}
