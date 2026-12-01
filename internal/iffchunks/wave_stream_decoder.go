// Package wave decodes WAVE audio in RIFF, RF64, and BW64 containers.
package iffchunks

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/wave/header"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const (
	headerBufferSize = 4 << 10
	blockSize        = 32 << 10
)

// Decoder reads WAVE PCM in a single pass. Use it from one goroutine at a time.
type Decoder struct {
	ctx       context.Context
	reader    *bufio.Reader
	format    header.StreamFormat
	remaining int64
	dataBytes int64
	dataStart int64
	seeker    io.Seeker
	input     *contextReader
	raw       [blockSize]byte
	integer   []int32
	float32   []float32
	float64   []float64
	intPlanes [header.MaxChannels][]int32
	f32Planes [header.MaxChannels][]float32
	f64Planes [header.MaxChannels][]float64
}

// Open reads WAVE metadata and stops at the audio data. The caller owns r
// and must keep it open until decoding finishes.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	return open(ctx, r, nil)
}

// OpenWithTags opens WAVE and retains bounded INFO and ID3 metadata found
// before the audio data.
func OpenWithTags(ctx context.Context, r io.Reader) (*Decoder, tagdata.Result, error) {
	var result tagdata.Result
	decoder, err := open(ctx, r, &result)
	return decoder, result, err
}

func open(ctx context.Context, r io.Reader, tags *tagdata.Result) (*Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("nil WAVE reader")
	}
	input := &contextReader{
		ctx:    ctx,
		reader: r,
	}
	stream := bufio.NewReaderSize(input, headerBufferSize)
	format, remaining, err := header.ReadStreamHeader(stream, tags)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	if remaining >= 0 && remaining%int64(format.FrameSize) != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	d := &Decoder{
		ctx:       ctx,
		reader:    stream,
		format:    format,
		remaining: remaining,
		dataBytes: remaining,
		input:     input,
	}
	if seeker, ok := r.(io.Seeker); ok {
		if position, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			d.seeker, d.dataStart = seeker, position-int64(stream.Buffered())
		}
	}
	return d, nil
}

// Format reports the channel count and the decoded sample depth. IEEE float
// converts to signed 32-bit PCM. G.711 expands to signed 16-bit PCM.
func (d *Decoder) Format() (channels, bitsPerSample int) {
	depth := d.format.Bits
	switch d.format.Tag {
	case header.FloatTag:
		depth = 32
	case header.ALawTag, header.MuLawTag:
		depth = 16
	}
	return d.format.Channels, depth
}

// SampleRate reports the sample rate in Hz.
func (d *Decoder) SampleRate() int { return d.format.SampleRate }

// ChannelMask reports the WAVEFORMATEXTENSIBLE speaker mask, or zero when
// unspecified. Channel slices arrive in increasing speaker-bit order.
func (d *Decoder) ChannelMask() uint32 { return d.format.ChannelMask }

// FloatPCM reports whether the source stores IEEE floating-point samples.
func (d *Decoder) FloatPCM() bool { return d.format.Tag == header.FloatTag }

// PCMFormat reports the native representation, sample rate, and layout.
// Companded G.711 expands to signed 16-bit samples.
func (d *Decoder) PCMFormat() audio.Format {
	f := d.format
	kind := audio.SignedPCM
	_, depth := d.Format()
	switch {
	case d.FloatPCM():
		kind, depth = audio.FloatPCM, f.Bits
	case f.Tag == header.PCMTag:
		depth = f.ValidBits
		if f.Bits == 8 {
			kind = audio.UnsignedPCM
		}
	}
	return audio.Format{
		RateHz: f.SampleRate,
		Layout: audio.LayoutFromMask(f.Channels, f.ChannelMask),
		Encoding: audio.Encoding{
			Kind: kind,
			Bits: depth,
		},
	}
}

// FrameCount reports the number of frames in a sized audio chunk.
func (d *Decoder) FrameCount() (int64, bool) {
	return d.dataBytes / int64(d.format.FrameSize), d.dataBytes >= 0
}

// CanSeek reports whether exact frame seeks are available.
func (d *Decoder) CanSeek() bool { return d.seeker != nil && d.dataBytes >= 0 }

// SeekFrame sets the position in a sized audio chunk on a seekable reader.
func (d *Decoder) SeekFrame(frame int64) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	count, _ := d.FrameCount()
	if !d.CanSeek() || frame < 0 || frame > count {
		return errors.New("invalid WAVE frame seek")
	}
	offset := frame * int64(d.format.FrameSize)
	if _, err := d.seeker.Seek(d.dataStart+offset, io.SeekStart); err != nil {
		return err
	}
	d.input.emptyRead = 0
	d.reader.Reset(d.input)
	d.remaining = d.dataBytes - offset
	return nil
}

// Close releases the decoder and leaves the input open.
func (d *Decoder) Close() error { return nil }

// BufferedInput reports input bytes read ahead of the last returned block.
func (d *Decoder) BufferedInput() int { return d.reader.Buffered() }

// NextBlock returns a borrowed block without changing representation.
func (d *Decoder) NextBlock() (any, error) {
	src, frames, err := d.readBlock()
	if err != nil {
		return nil, err
	}
	f := d.format
	capacity := d.capacity()
	if d.FloatPCM() {
		if f.Bits == 32 {
			planes := d.float32Block(frames)
			for ch, dst := range planes {
				for i := range dst {
					offset := ch*4 + i*f.FrameSize
					dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(src[offset:]))
				}
			}
			return audio.Buffer[float32](planes), nil
		}
		if d.float64 == nil {
			d.float64 = make([]float64, capacity*f.Channels)
		}
		planes := audio.BufferPlanes(d.f64Planes[:f.Channels], d.float64, frames, capacity)
		for ch, dst := range planes {
			for i := range dst {
				offset := ch*8 + i*f.FrameSize
				dst[i] = math.Float64frombits(binary.LittleEndian.Uint64(src[offset:]))
			}
		}
		return audio.Buffer[float64](planes), nil
	}
	planes := d.integerBlock(frames)
	switch {
	case f.Tag == header.PCMTag && f.Bits == 16 && f.Channels == 2:
		stereo16(planes[0], planes[1], src)
	default:
		d.unpack(planes, src)
	}
	if f.Tag == header.PCMTag && f.ValidBits != f.Bits {
		for _, plane := range planes {
			for i := range plane {
				plane[i] >>= f.Bits - f.ValidBits
			}
		}
	}
	return audio.Buffer[int32](planes), nil
}

func (d *Decoder) integerBlock(frames int) [][]int32 {
	capacity := d.capacity()
	channels := d.format.Channels
	if d.integer == nil {
		d.integer = make([]int32, capacity*channels)
	}
	return audio.BufferPlanes(d.intPlanes[:channels], d.integer, frames, capacity)
}

func (d *Decoder) float32Block(frames int) [][]float32 {
	capacity := d.capacity()
	channels := d.format.Channels
	if d.float32 == nil {
		d.float32 = make([]float32, capacity*channels)
	}
	return audio.BufferPlanes(d.f32Planes[:channels], d.float32, frames, capacity)
}

// Decode calls consume synchronously for each block of signed PCM. Slices are
// read-only and valid only during the call. Floating-point samples outside
// [-1, 1] saturate, and NaN maps to zero.
func (d *Decoder) Decode(consume func(channels [][]int32)) error {
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var planes [][]int32
		switch block := block.(type) {
		case audio.Buffer[float32]:
			planes = d.integerBlock(block.Frames())
			for ch, src := range block {
				for i, value := range src {
					planes[ch][i] = signedFloat(float64(value))
				}
			}
		case audio.Buffer[float64]:
			planes = d.integerBlock(block.Frames())
			for ch, src := range block {
				for i, value := range src {
					planes[ch][i] = signedFloat(value)
				}
			}
		case audio.Buffer[int32]:
			planes = block
			if d.format.Tag != header.PCMTag {
				break
			}
			shift := d.format.Bits - d.format.ValidBits
			if d.format.Bits == 8 || shift != 0 {
				for _, plane := range planes {
					for i, value := range plane {
						value <<= shift
						if d.format.Bits == 8 {
							value -= 128
						}
						plane[i] = value
					}
				}
			}
		}
		consume(planes)
	}
}

// DecodeFloat calls consume with IEEE float samples before saturation.
// Float64 input is narrowed to float32. The slices are borrowed for the call.
func (d *Decoder) DecodeFloat(consume func(channels [][]float32)) error {
	if !d.FloatPCM() {
		return header.ErrUnsupported
	}
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		planes, ok := block.(audio.Buffer[float32])
		if !ok {
			block := block.(audio.Buffer[float64])
			planes = d.float32Block(block.Frames())
			for ch, src := range block {
				for i, value := range src {
					planes[ch][i] = float32(value)
				}
			}
		}
		consume(planes)
	}
}

func (d *Decoder) capacity() int {
	blockBytes := len(d.raw)
	if d.format.Bits == 24 {
		// Reserve one byte for the last overlapping 24-bit sample load.
		blockBytes--
	}
	return blockBytes / d.format.FrameSize
}

func (d *Decoder) readBlock() ([]byte, int, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, 0, err
	}
	if d.remaining == 0 {
		return nil, 0, io.EOF
	}
	stride := d.format.FrameSize
	target := d.raw[:d.capacity()*stride]
	if d.remaining > 0 {
		target = target[:min(d.remaining, int64(len(target)))]
	}
	n, err := io.ReadFull(d.reader, target)
	if ctxErr := d.ctx.Err(); ctxErr != nil {
		return nil, 0, ctxErr
	}
	if d.remaining > 0 {
		if errors.Is(err, io.EOF) {
			return nil, 0, io.ErrUnexpectedEOF
		}
		if err != nil {
			return nil, 0, err
		}
		d.remaining -= int64(n)
	} else if err != nil {
		if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, 0, err
		}
		d.remaining = 0
	}
	if n%stride != 0 {
		return nil, 0, io.ErrUnexpectedEOF
	}
	if n == 0 {
		return nil, 0, io.EOF
	}
	return target[:n], n / stride, nil
}

func (d *Decoder) unpack(block [][]int32, src []byte) {
	format := d.format
	width := format.Bits / 8
	for ch, dst := range block {
		input := src[ch*width:]
		switch format.Tag {
		case header.PCMTag:
			unpackPCM(dst, input, format.FrameSize, width)
		case header.ALawTag:
			unpackCompanded(dst, input, format.FrameSize, &aLawTable)
		case header.MuLawTag:
			unpackCompanded(dst, input, format.FrameSize, &muLawTable)
		}
	}
}

func unpackPCM(dst []int32, src []byte, stride, width int) {
	switch width {
	case 1:
		for i := range dst {
			dst[i] = int32(src[i*stride])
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
