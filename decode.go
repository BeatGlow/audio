package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"reflect"
	"slices"
)

// ErrUnsupportedSampleRate means the decoder cannot provide the requested rate.
var ErrUnsupportedSampleRate = errors.New("unsupported sample rate")

// DecodeOption configures a decoder before its factory opens the input.
type DecodeOption func(*DecodeConfig) error

// WithSampleRate requires output at rate Hz.
func WithSampleRate(rate int) DecodeOption {
	return func(c *DecodeConfig) error {
		if rate <= 0 {
			return fmt.Errorf("%w: %d Hz", ErrUnsupportedSampleRate, rate)
		}
		c.SampleRate = rate
		return nil
	}
}

// WithResampling allows conversion when a decoder cannot render at the requested rate.
func WithResampling() DecodeOption {
	return func(c *DecodeConfig) error {
		c.Resampling = true
		return nil
	}
}

// WithBlockConversion allows decoding to a different sample encoding or depth.
func WithBlockConversion() DecodeOption {
	return func(c *DecodeConfig) error {
		c.BlockConversion = true
		return nil
	}
}

// WithICY sets the audio byte interval and station name of an ICY stream.
func WithICY(interval int, stationName string) DecodeOption {
	return func(c *DecodeConfig) error {
		if interval <= 0 {
			return errors.New("ICY metadata interval must be positive")
		}
		c.ICYInterval, c.ICYStationName = interval, stationName
		return nil
	}
}

// BlockDecoder pulls typed planar PCM on the caller's goroutine.
type BlockDecoder[T Sample] interface {
	PCMFormat() Format

	// NextBlock returns a nonempty block or a terminal error. End of input
	// is reported as io.EOF.
	NextBlock() (Block[T], error)

	// Close releases decoder resources. The caller owns the input.
	Close() error
}

// FrameCounter reports the decoded presentation frame count when known.
type FrameCounter interface {
	FrameCount() (int64, bool)
}

// FrameSeeker seeks to an exact, zero-based presentation frame. Seeking to
// the frame count positions the decoder at the end of the input.
type FrameSeeker interface {
	SeekFrame(int64) error
}

// Decoder pulls typed PCM and reports metadata on the same goroutine.
type Decoder[T Sample] interface {
	BlockDecoder[T]
	Metadata() Metadata
	TakeMetadataUpdates() []MetadataUpdate
}

// NewDecoder selects a registered format and decodes it as planar samples of T.
// Pass nil for decoder-owned blocks. A supplied dst must have one equally
// sized, nonempty plane per output channel. NextBlock reuses those planes.
func NewDecoder[T Sample](r io.Reader, dst Block[T], options ...DecodeOption) (Decoder[T], error) {
	return NewDecoderContext(context.Background(), r, dst, options...)
}

// NewDecoderContext opens a typed decoder whose I/O uses ctx.
// The caller owns the input.
func NewDecoderContext[T Sample](ctx context.Context, r io.Reader, dst Block[T], options ...DecodeOption) (Decoder[T], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var config DecodeConfig
	for _, option := range options {
		if option == nil {
			return nil, errors.New("nil decode option")
		}
		if err := option(&config); err != nil {
			return nil, err
		}
	}
	native, err := openRegisteredDecoder(ctx, r, config)
	if err != nil {
		return nil, err
	}
	d, err := makeDecoder(ctx, native, dst, config)
	if err != nil {
		return nil, errors.Join(err, native.Close())
	}
	return d, nil
}

type decodeCursor[T Sample] struct {
	ctx              context.Context
	native           *registeredDecoder
	format           Format
	read             func() (Block[T], error)
	seek             func(int64) error
	metadata         Metadata
	updates, pending []MetadataUpdate
	frames           int64
	terminal         error
}

func makeDecoder[T Sample](ctx context.Context, native *registeredDecoder, dst Block[T], config DecodeConfig) (Decoder[T], error) {
	format := native.PCMFormat()
	encoding := outputEncoding[T](format.Encoding)
	if encoding != format.Encoding && !config.BlockConversion {
		return nil, fmt.Errorf("%w: source encoding %+v cannot be decoded into %v without block conversion",
			ErrFormat, format.Encoding, reflect.TypeFor[T]())
	}
	format.Encoding = encoding
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if dst != nil {
		if len(dst) != len(format.Layout) {
			return nil, fmt.Errorf("%w: block has %d planes, want %d", ErrFormat, len(dst), len(format.Layout))
		}
		if len(dst[0]) == 0 || !validPlanes(dst, len(dst), len(dst[0])) {
			return nil, fmt.Errorf("%w: block must have equally sized, nonempty planes", ErrFormat)
		}
	}
	d := &decodeCursor[T]{
		ctx:    ctx,
		native: native,
		format: format,
		seek:   native.backend.SeekFrame,
	}
	if readMetadata := native.backend.Metadata; readMetadata != nil {
		d.metadata = readMetadata()
	}
	d.read = nativeBlockReader[T](native, encoding)
	resample := config.SampleRate != 0 && config.SampleRate != format.RateHz
	if resample && !config.Resampling {
		return nil, fmt.Errorf(
			"%w: requested %d Hz, decoder outputs %d Hz",
			ErrUnsupportedSampleRate,
			config.SampleRate,
			format.RateHz,
		)
	}
	if dst != nil || resample {
		source, err := newDecoderSource[T](positionableDecoder{native}, native.PCMFormat(), native.NextBlock, encoding)
		if err != nil {
			return nil, err
		}
		if resample {
			source, err = ResampleSource(source, config.SampleRate)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrUnsupportedSampleRate, err)
			}
			d.format.RateHz = config.SampleRate
		}
		d.read = bufferedBlockReader(source, dst)
		if d.seek != nil {
			d.seek = source.(FrameSeeker).SeekFrame
		}
	}
	seeker := decoderSeeker[T]{d}
	counter := decoderCounter[T]{d}
	switch {
	case d.seek != nil && native.backend.FrameCount != nil:
		return struct {
			Decoder[T]
			FrameCounter
			FrameSeeker
		}{
			d,
			counter,
			seeker,
		}, nil
	case native.backend.FrameCount != nil:
		return struct {
			Decoder[T]
			FrameCounter
		}{
			d,
			counter,
		}, nil
	case d.seek != nil:
		return struct {
			Decoder[T]
			FrameSeeker
		}{
			d,
			seeker,
		}, nil
	default:
		return d, nil
	}
}

func outputEncoding[T Sample](native Encoding) Encoding {
	t := reflect.TypeFor[T]()
	var kind Kind
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32:
		kind = SignedPCM
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		kind = UnsignedPCM
	case reflect.Float32, reflect.Float64:
		kind = FloatPCM
	default:
		return Encoding{}
	}
	if kind == native.Kind && kind != FloatPCM {
		return Encoding{
			Kind: kind,
			Bits: min(native.Bits, t.Bits()),
		}
	}
	return Encoding{
		Kind: kind,
		Bits: t.Bits(),
	}
}

func nativeBlockReader[T Sample](native *registeredDecoder, encoding Encoding) func() (Block[T], error) {
	input := native.backend.Format.Encoding
	conversion := newPCMConversion(input, encoding)
	var buffer Block[T]
	return func() (Block[T], error) {
		block, err := native.NextBlock()
		frames := framesInBlock(block)
		if frames == 0 {
			return nil, err
		}
		if input == encoding {
			if raw, ok := block.(Block[T]); ok {
				return raw, err
			}
		}
		channels := len(native.backend.Format.Layout)
		if buffer == nil {
			buffer = make(Block[T], channels)
		}
		for ch := range buffer {
			if cap(buffer[ch]) < frames {
				buffer[ch] = make([]T, frames)
			}
			out := buffer[ch][:frames]
			switch block := block.(type) {
			case Block[float32]:
				copyPCM[T, float32](out, block[ch], conversion)
			case Block[float64]:
				copyPCM[T, float64](out, block[ch], conversion)
			case Block[int32]:
				if input.Kind == UnsignedPCM {
					copyPCM[T, uint32](out, block[ch], conversion)
				} else {
					copyPCM[T, int32](out, block[ch], conversion)
				}
			}
			buffer[ch] = out
		}
		return buffer, err
	}
}

type positionableDecoder struct{ *registeredDecoder }

func (d positionableDecoder) FrameCount() (int64, bool) {
	if count := d.backend.FrameCount; count != nil {
		return count()
	}
	return 0, false
}
func (d positionableDecoder) SeekFrame(frame int64) error {
	if seek := d.backend.SeekFrame; seek != nil {
		return seek(frame)
	}
	return ErrSeekRequired
}

func bufferedBlockReader[T Sample](source Source[T], dst Block[T]) func() (Block[T], error) {
	const frameSize = 1024
	buffer := Buffer[T](slices.Clone(dst))
	if buffer == nil {
		buffer = make(Buffer[T], len(source.PCMFormat().Layout))
		for ch := range buffer {
			buffer[ch] = make([]T, frameSize)
		}
	}
	view := make(Block[T], len(buffer))
	return func() (Block[T], error) {
		n, err := source.ReadFrames(buffer)
		if n == 0 {
			return nil, err
		}
		for ch := range buffer {
			view[ch] = buffer[ch][:n:n]
		}
		return view, err
	}
}

func (d *decodeCursor[T]) PCMFormat() Format  { return d.format.Clone() }
func (d *decodeCursor[T]) Metadata() Metadata { return d.metadata }
func (d *decodeCursor[T]) TakeMetadataUpdates() []MetadataUpdate {
	updates := d.updates
	d.updates = nil
	return updates
}

func (d *decodeCursor[T]) Close() error {
	if d.read == nil {
		return nil
	}
	d.read = nil
	return d.native.Close()
}

func (d *decodeCursor[T]) NextBlock() (Block[T], error) {
	if d.read == nil {
		return nil, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return nil, d.terminal
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	block, err := d.read()
	if len(block) != 0 {
		d.frames += int64(len(block[0]))
	} else if err == nil {
		err = io.ErrNoProgress
	}
	d.terminal = err
	if take := d.native.backend.TakeMetadataUpdates; take != nil {
		for _, update := range take() {
			if frame, ok := convertFrame(update.Frame, d.native.backend.Format.RateHz, d.format.RateHz); ok {
				update.Frame = frame
				d.pending = append(d.pending, update)
			}
		}
	}
	count := 0
	for _, update := range d.pending {
		if update.Frame > d.frames {
			break
		}
		count++
		d.metadata = update.Metadata
		if len(d.updates) == 64 {
			d.updates = d.updates[:0]
		}
		d.updates = append(d.updates, update)
	}
	d.pending = slices.Delete(d.pending, 0, count)
	if len(block) != 0 {
		return block, nil
	}
	return nil, err
}

type decoderCounter[T Sample] struct{ cursor *decodeCursor[T] }

func (c decoderCounter[T]) FrameCount() (int64, bool) {
	d := c.cursor
	if count := d.native.backend.FrameCount; count != nil {
		if frames, known := count(); known {
			return convertFrame(frames, d.native.backend.Format.RateHz, d.format.RateHz)
		}
	}
	return 0, false
}

type decoderSeeker[T Sample] struct{ cursor *decodeCursor[T] }

func (s decoderSeeker[T]) SeekFrame(frame int64) error {
	d := s.cursor
	if d.read == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if frame < 0 {
		return fmt.Errorf("invalid seek frame %d", frame)
	}
	var terminal error
	if count, known := (decoderCounter[T]{d}).FrameCount(); known {
		if frame > count {
			return fmt.Errorf("invalid seek frame %d beyond %d", frame, count)
		}
		if frame == count {
			terminal = io.EOF
		}
	}
	if terminal == nil {
		if err := d.seek(frame); err != nil {
			return err
		}
	}
	d.frames, d.terminal, d.pending = frame, terminal, nil
	if readMetadata := d.native.backend.Metadata; readMetadata != nil {
		d.metadata = readMetadata()
	}
	if take := d.native.backend.TakeMetadataUpdates; take != nil {
		_ = take()
	}
	d.updates = []MetadataUpdate{{
		Frame:    frame,
		Exact:    true,
		Metadata: d.metadata,
	}}
	return nil
}

func convertFrame(frame int64, inputRate, outputRate int) (int64, bool) {
	if frame < 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(uint64(frame), uint64(outputRate))
	if hi >= uint64(inputRate) {
		return 0, false
	}
	quotient, rest := bits.Div64(hi, lo, uint64(inputRate))
	if rest != 0 {
		quotient++
		if quotient == 0 {
			return 0, false
		}
	}
	return int64(quotient), int64(quotient) >= 0
}
