package dsd

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

const dsfBlockSize = 4096

// DSD64 encodes PCM as DSD64 in a DSF container. The bit rate uses the input
// clock's 44.1 or 48 kHz family. Float samples are clipped to [-1, 1], and NaN
// samples are treated as silence.
type DSD64 struct{}

// DSD128 encodes PCM as DSD128 in a DSF container.
type DSD128 struct{}

// DSD256 encodes PCM as DSD256 in a DSF container.
type DSD256 struct{}

// DSD512 encodes PCM as DSD512 in a DSF container.
type DSD512 struct{}

// DSD1024 encodes PCM as DSD1024 in a DSF container.
type DSD1024 struct{}

var (
	_ audio.EncoderSpec = DSD64{}
	_ audio.EncoderSpec = DSD128{}
	_ audio.EncoderSpec = DSD256{}
	_ audio.EncoderSpec = DSD512{}
	_ audio.EncoderSpec = DSD1024{}
)

func (DSD64) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openPCMEncoder(ctx, w, config, 64)
}

func (DSD128) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openPCMEncoder(ctx, w, config, 128)
}

func (DSD256) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openPCMEncoder(ctx, w, config, 256)
}

func (DSD512) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openPCMEncoder(ctx, w, config, 512)
}

func (DSD1024) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openPCMEncoder(ctx, w, config, 1024)
}

type pcmEncoder[T audio.Sample] struct {
	ctx        context.Context
	dst        io.Writer
	seeker     io.WriteSeeker
	start      int64
	format     audio.Format
	bitRate    int
	ratio      int
	frameCount int64
	known      bool
	frames     int64
	samples    uint64
	blocks     uint64
	channels   int
	previous   []float64
	modulators []modulator
	block      [][]byte
	blockPos   int
	partial    []byte
	bitPos     int
	current    []float64
	values     []float64
	closed     bool
	failed     error
}

type modulator struct {
	first  float64
	second float64
}

func openPCMEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig, multiplier int) (audio.EncodeBackend, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	format := config.PCMFormat()
	base, ok := dsdBaseRate(format.RateHz)
	if !ok || len(format.Layout) == 0 || len(format.Layout) > 6 || dsfChannelType(format.Layout) == 0 {
		return nil, fmt.Errorf("%w: DSD requires a 44.1 or 48 kHz family rate and one to six channels", audio.ErrFormat)
	}
	bitRate := base * multiplier
	ratio := bitRate / format.RateHz
	if ratio < 1 || bitRate%format.RateHz != 0 {
		return nil, fmt.Errorf("%w: PCM rate %d does not divide DSD rate %d", audio.ErrFormat, format.RateHz, bitRate)
	}
	if config.StrictMetadata() && (len(config.Metadata().SourceTags()) > 0 || len(config.Metadata().Artwork()) > 0) {
		return nil, fmt.Errorf("%w: DSF metadata is not supported", audio.ErrUnsupportedEncodeOption)
	}
	switch format.Encoding.Kind {
	case audio.SignedPCM:
		return openTypedEncoder[int32](ctx, w, config, format, bitRate, ratio)
	case audio.UnsignedPCM:
		return openTypedEncoder[uint32](ctx, w, config, format, bitRate, ratio)
	case audio.FloatPCM:
		if format.Encoding.Bits == 32 {
			return openTypedEncoder[float32](ctx, w, config, format, bitRate, ratio)
		}
		return openTypedEncoder[float64](ctx, w, config, format, bitRate, ratio)
	default:
		return nil, fmt.Errorf("%w: unsupported PCM representation", audio.ErrFormat)
	}
}

func openTypedEncoder[T audio.Sample](ctx context.Context, w io.Writer, config audio.EncodeConfig,
	format audio.Format, bitRate, ratio int,
) (audio.EncodeBackend, error) {
	seeker, seekable := w.(io.WriteSeeker)
	frameCount, known := config.FrameCount()
	if !known && !seekable {
		return nil, audio.ErrEncodeSeekRequired
	}
	if known && uint64(frameCount) > math.MaxUint64/uint64(ratio) {
		return nil, fmt.Errorf("%w: DSD sample count overflows", audio.ErrEncodeFrameCount)
	}
	if known {
		blocks := ceilDSFBlocks(uint64(frameCount) * uint64(ratio))
		maxBlocks := uint64(math.MaxInt64-92) / uint64(len(format.Layout)*dsfBlockSize)
		if blocks > maxBlocks {
			return nil, fmt.Errorf("%w: DSF stream size overflows", audio.ErrEncodeFrameCount)
		}
	}
	start := int64(0)
	if seekable {
		position, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, fmt.Errorf("DSF encoder: locate stream: %w", err)
		}
		start = position
	}
	enc := &pcmEncoder[T]{
		ctx: ctx, dst: w, seeker: seeker, start: start, format: format, bitRate: bitRate,
		ratio: ratio, frameCount: frameCount, known: known, channels: len(format.Layout),
		previous: make([]float64, len(format.Layout)), modulators: make([]modulator, len(format.Layout)),
		block: make([][]byte, len(format.Layout)), partial: make([]byte, len(format.Layout)),
		current: make([]float64, len(format.Layout)), values: make([]float64, len(format.Layout)),
	}
	for ch := range enc.block {
		enc.block[ch] = make([]byte, dsfBlockSize)
	}
	if known {
		enc.samples = uint64(frameCount) * uint64(ratio)
		enc.blocks = ceilDSFBlocks(enc.samples)
	}
	if err := enc.writeHeader(enc.samples, enc.blocks, known); err != nil {
		return nil, fmt.Errorf("DSF encoder: write header: %w", err)
	}
	return enc, nil
}

func dsdBaseRate(rate int) (int, bool) {
	for _, base := range [...]int{44100, 48000} {
		if rate < base || rate%base != 0 {
			continue
		}
		multiple := rate / base
		if multiple <= 16 && multiple&(multiple-1) == 0 {
			return base, true
		}
	}
	return 0, false
}

func ceilDSFBlocks(samples uint64) uint64 {
	blockSamples := uint64(dsfBlockSize * 8)
	blocks := samples / blockSamples
	if samples%blockSamples != 0 {
		blocks++
	}
	return blocks
}

func (e *pcmEncoder[T]) WriteFrames(input audio.Buffer[T]) (int, error) {
	if e.closed {
		return 0, io.ErrClosedPipe
	}
	if e.failed != nil {
		return 0, e.failed
	}
	if err := e.ctx.Err(); err != nil {
		return 0, e.fail(err)
	}
	frames := input.Frames()
	if len(input) != e.channels {
		return 0, fmt.Errorf("%w: DSF encoder requires %d planes", audio.ErrFormat, e.channels)
	}
	for _, plane := range input {
		if len(plane) != frames {
			return 0, fmt.Errorf("%w: DSF encoder planes have different lengths", audio.ErrFormat)
		}
	}
	if e.known && int64(frames) > e.frameCount-e.frames {
		return 0, audio.ErrEncodeFrameCount
	}
	for frame := range frames {
		if frame&255 == 0 {
			if err := e.ctx.Err(); err != nil {
				return frame, e.fail(err)
			}
		}
		for ch := range e.current {
			value, ok := pcmValue(input[ch][frame], e.format.Encoding)
			if !ok {
				return frame, fmt.Errorf("%w: PCM value outside its encoding range", audio.ErrFormat)
			}
			e.current[ch] = value
		}
		for step := range e.ratio {
			fraction := float64(step+1) / float64(e.ratio)
			for ch, value := range e.current {
				interpolated := value
				if e.frames > 0 || frame > 0 {
					interpolated = e.previous[ch] + (value-e.previous[ch])*fraction
				}
				e.values[ch] = interpolated
			}
			if err := e.writeDSDFrame(e.values); err != nil {
				return frame, e.fail(err)
			}
		}
		copy(e.previous, e.current)
	}
	e.frames += int64(frames)
	return frames, nil
}

func pcmValue[T audio.Sample](sample T, encoding audio.Encoding) (float64, bool) {
	switch encoding.Kind {
	case audio.SignedPCM:
		return float64(sample) / math.Ldexp(1, encoding.Bits-1), true
	case audio.UnsignedPCM:
		center := math.Ldexp(1, encoding.Bits-1)
		value := float64(sample)
		return (value - center) / center, true
	case audio.FloatPCM:
		value := float64(sample)
		if math.IsNaN(value) {
			return 0, true
		}
		return max(-1, min(1, value)), true
	default:
		return 0, false
	}
}

func (e *pcmEncoder[T]) writeDSDFrame(inputs []float64) error {
	for ch, input := range inputs {
		x := input
		m := &e.modulators[ch]
		quantized := x + 2*m.first + m.second
		bit := quantized >= 0
		value := -1.0
		if bit {
			value = 1
			e.partial[ch] |= 1 << e.bitPos
		}
		error := x - value
		m.first += error
		m.second += m.first
	}
	e.bitPos++
	if e.bitPos == 8 {
		for ch := range e.block {
			e.block[ch][e.blockPos] = e.partial[ch]
			e.partial[ch] = 0
		}
		e.blockPos++
		e.bitPos = 0
		if e.blockPos == dsfBlockSize {
			return e.flushBlock()
		}
	}
	return nil
}

func (e *pcmEncoder[T]) Finish() error {
	if e.closed {
		return e.failed
	}
	if e.failed != nil {
		e.closed = true
		return e.failed
	}
	if err := e.ctx.Err(); err != nil {
		e.closed = true
		return e.fail(err)
	}
	if e.known && e.frames != e.frameCount {
		e.closed = true
		return e.fail(fmt.Errorf("%w: received %d of %d frames", audio.ErrEncodeFrameCount, e.frames, e.frameCount))
	}
	if uint64(e.frames) > math.MaxUint64/uint64(e.ratio) {
		e.closed = true
		return e.fail(fmt.Errorf("%w: DSD sample count overflows", audio.ErrEncodeFrameCount))
	}
	e.samples = uint64(e.frames) * uint64(e.ratio)
	e.blocks = ceilDSFBlocks(e.samples)
	maxBlocks := uint64(math.MaxInt64-92) / uint64(e.channels*dsfBlockSize)
	if e.blocks > maxBlocks {
		e.closed = true
		return e.fail(fmt.Errorf("%w: DSF stream size overflows", audio.ErrEncodeFrameCount))
	}
	if e.bitPos > 0 {
		for ch := range e.block {
			e.block[ch][e.blockPos] = e.partial[ch]
		}
		e.blockPos++
	}
	if e.blockPos > 0 {
		for ch := range e.block {
			for pos := e.blockPos; pos < dsfBlockSize; pos++ {
				e.block[ch][pos] = 0x96
			}
		}
		if err := e.flushBlock(); err != nil {
			e.closed = true
			return e.fail(err)
		}
	}
	if e.seeker != nil {
		if err := e.writeHeader(e.samples, e.blocks, true); err != nil {
			e.closed = true
			return e.fail(err)
		}
	}
	e.closed = true
	return nil
}

func (e *pcmEncoder[T]) Release() error {
	e.closed = true
	return nil
}

func (e *pcmEncoder[T]) writeHeader(samples, blocks uint64, final bool) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	var header [92]byte
	le := binary.LittleEndian
	copy(header[:4], "DSD ")
	le.PutUint64(header[4:], 28)
	fileSize := uint64(92) + blocks*uint64(e.channels*dsfBlockSize)
	le.PutUint64(header[12:], fileSize)
	le.PutUint64(header[20:], 0)
	copy(header[28:32], "fmt ")
	le.PutUint64(header[32:], 52)
	le.PutUint32(header[40:], 1)
	le.PutUint32(header[44:], 0)
	le.PutUint32(header[48:], uint32(dsfChannelType(e.format.Layout)))
	le.PutUint32(header[52:], uint32(e.channels))
	le.PutUint32(header[56:], uint32(e.bitRate))
	le.PutUint32(header[60:], 1)
	le.PutUint64(header[64:], samples)
	le.PutUint32(header[72:], dsfBlockSize)
	le.PutUint32(header[76:], 0)
	copy(header[80:84], "data")
	le.PutUint64(header[84:], 12+blocks*uint64(e.channels*dsfBlockSize))
	if !final || e.seeker == nil {
		return writeAll(e.dst, header[:])
	}
	end, err := e.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := e.seeker.Seek(e.start, io.SeekStart); err != nil {
		return err
	}
	if err := writeAll(e.dst, header[:]); err != nil {
		return err
	}
	_, err = e.seeker.Seek(end, io.SeekStart)
	return err
}

func (e *pcmEncoder[T]) flushBlock() error {
	for ch := range e.block {
		if err := writeAll(e.dst, e.block[ch]); err != nil {
			return err
		}
		clear(e.block[ch])
	}
	e.blockPos = 0
	return nil
}

func (e *pcmEncoder[T]) fail(err error) error {
	if err == nil {
		return nil
	}
	if e.failed == nil {
		e.failed = err
	}
	return e.failed
}

func writeAll(dst io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := dst.Write(data)
		if n < 0 || n > len(data) {
			return fmt.Errorf("DSF encoder: invalid write count %d", n)
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}

func dsfChannelType(layout audio.Layout) int {
	switch {
	case len(layout) == 1 && layout[0] == audio.Mono:
		return 1
	case len(layout) == 2 && layout[0] == audio.FrontLeft && layout[1] == audio.FrontRight:
		return 2
	case sameLayout(layout, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}):
		return 3
	case sameLayout(layout, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight}):
		return 4
	case sameLayout(layout, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer}):
		return 5
	case sameLayout(layout, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackLeft, audio.BackRight}):
		return 6
	case sameLayout(layout, audio.Surround51Layout):
		return 7
	default:
		return 0
	}
}

func sameLayout(left, right audio.Layout) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
