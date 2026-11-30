package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"reflect"
	"slices"
	"time"

	"github.com/BeatGlow/audio/tag"
)

// ErrUnsupportedSampleRate means the decoder cannot provide the requested rate.
var ErrUnsupportedSampleRate = errors.New("audio: unsupported sample rate")

// ErrInvalidTrack means that a requested track number is invalid or absent.
var ErrInvalidTrack = errors.New("audio: invalid track")

// ErrTrackSelectionUnsupported means that the format does not select tracks by number.
var ErrTrackSelectionUnsupported = errors.New("audio: track selection is unsupported for this format")

// DecodeOption configures a decoder before it opens the input.
type DecodeOption func(*DecodeConfig) error

// WithTrack selects one track by its source number. CD-DA, BIN/CUE, and SACD
// use disc track numbers, with 0 selecting the first pregap when available.
// Without this option those formats present the full audio disc or area.
func WithTrack(number int) DecodeOption {
	return func(c *DecodeConfig) error {
		if number < 0 {
			return fmt.Errorf("%w: %d", ErrInvalidTrack, number)
		}
		c.trackNumber, c.selectTrack = number, true
		return nil
	}
}

// WithSampleRate requests output at rate Hz. The decoder uses that rate
// natively when possible and resamples otherwise.
func WithSampleRate(rate int) DecodeOption {
	return func(c *DecodeConfig) error {
		if rate <= 0 {
			return fmt.Errorf("%w: %d Hz", ErrUnsupportedSampleRate, rate)
		}
		c.SampleRate = rate
		return nil
	}
}

// WithICY sets the audio byte interval and station name of an ICY stream.
func WithICY(interval int, stationName string) DecodeOption {
	return func(c *DecodeConfig) error {
		if interval <= 0 {
			return errors.New("audio: ICY metadata interval must be positive")
		}
		c.ICYInterval, c.ICYStationName = interval, stationName
		return nil
	}
}

// ErrMatroskaPacketLimit indicates that decoding would exceed the configured
// cumulative Matroska or WebM packet limit.
var ErrMatroskaPacketLimit = errors.New("audio: Matroska packet limit exceeded")

// WithMatroskaPacketLimit bounds the number of packets read by the built-in
// Matroska or WebM decoder. Zero leaves the cumulative limit unset. Negative
// limits are invalid. Other decoder formats ignore this option.
//
// Each selected packet counts, including each frame of a lace and any packets
// read while opening candidate audio tracks. The decoder returns
// [ErrMatroskaPacketLimit] if another selected packet would exceed the limit.
func WithMatroskaPacketLimit(limit int) DecodeOption {
	return func(c *DecodeConfig) error {
		if limit < 0 {
			return errors.New("audio: Matroska packet limit must be nonnegative")
		}
		c.matroskaPacketLimit = limit
		return nil
	}
}

// FrameCounter reports the presentation frame count at the output sample rate.
// The boolean is false when the count is unknown.
type FrameCounter interface {
	FrameCount() (int64, bool)
}

// FrameSeeker seeks to an exact, zero-based frame in the output timeline.
// If the frame count is known, seeking to it positions the source at EOF.
// Use [FrameAt] to convert a time to a frame number.
type FrameSeeker interface {
	SeekFrame(int64) error
}

// RegisteredFormatSource reports the format name used to open a decoder.
// Decoders adapted with [NewDecoderFromBackend] report an empty name.
type RegisteredFormatSource interface {
	RegisteredFormat() string
}

// Decoder reads typed, planar PCM and metadata from one cursor. Serialize calls.
// The caller owns the input and must keep it open while decoding or reading
// file-backed artwork. Decoders from [NewDecoder] implement [RegisteredFormatSource].
// Some decoders also implement [FrameSeeker], [FrameCounter] and [DurationSource].
type Decoder[T Sample] interface {
	Source[T]

	// NextBlock returns the next nonempty block, or a terminal error.
	// Its read-only planes are borrowed until the next read, seek or close.
	// ReadFrames and NextBlock advance the same cursor.
	NextBlock() (Buffer[T], error)

	// Metadata reports the latest snapshot at the position already delivered.
	Metadata() tag.Metadata

	// TakeMetadataUpdates drains pending snapshots in presentation order.
	// Frame offsets use the output sample rate. If the queue fills, older
	// updates are discarded. A successful seek replaces the queue.
	TakeMetadataUpdates() []tag.Update

	// Close releases decoder resources. It leaves the input open.
	Close() error
}

// NewDecoder selects a registered format at r's current position and converts
// samples to T when needed. Import the desired format packages before opening.
// File inputs may also identify a format by name or device.
// Matching integer types retain the native valid bits when they fit in T.
// The caller owns r. To interrupt a blocked read, cancel the underlying
// transport or close it. The decoder observes ctx before and after probing
// and uses it for subsequent reads and seeks. A nil context returns [ErrNilContext].
func NewDecoder[T Sample](ctx context.Context, r io.Reader, options ...DecodeOption) (Decoder[T], error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var config DecodeConfig
	for _, option := range options {
		if option == nil {
			return nil, errors.New("audio: nil decode option")
		}
		if err := option(&config); err != nil {
			return nil, err
		}
	}
	native, err := openRegisteredDecoder(ctx, r, config)
	if err != nil {
		return nil, err
	}
	d, err := makeDecoder[T](ctx, native, config)
	if err != nil {
		return nil, errors.Join(err, native.Close())
	}
	return d, nil
}

// NewDecoderFromBackend adapts an already opened backend to typed PCM.
// A successful decoder owns the backend. If opening fails, the caller
// retains ownership. The backend's Format specifies the output sample rate.
func NewDecoderFromBackend[T Sample](ctx context.Context, backend DecodeBackend) (Decoder[T], error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backend.Read == nil || backend.Close == nil {
		return nil, fmt.Errorf("%w: decoder backend needs read and close operations", ErrFormat)
	}
	backend.Format = backend.Format.Clone()
	return makeDecoder[T](ctx, &registeredDecoder{backend: backend}, DecodeConfig{})
}

type decodeCursor[T Sample] struct {
	ctx              context.Context
	native           *registeredDecoder
	format           Format
	read             func() (Buffer[T], error)
	seek             func(int64) error
	metadata         tag.Metadata
	updates, pending []tag.Update
	frames           int64
	terminal         error
	block, view      Buffer[T]
	offset           int
}

func makeDecoder[T Sample](ctx context.Context, native *registeredDecoder, config DecodeConfig) (Decoder[T], error) {
	format := native.PCMFormat()
	encoding := outputEncoding[T](format.Encoding)
	format.Encoding = encoding
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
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
	if config.SampleRate != 0 && config.SampleRate != format.RateHz {
		source, err := newDecoderSource[T](positionableDecoder{native}, native.PCMFormat(), native.NextBlock, encoding)
		if err != nil {
			return nil, err
		}
		source, err = ResampleSource(source, config.SampleRate)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnsupportedSampleRate, err)
		}
		d.format.RateHz = config.SampleRate
		d.read = bufferedBlockReader(source)
		if d.seek != nil {
			d.seek = source.(FrameSeeker).SeekFrame
		}
	}
	seeker := decoderSeeker[T]{d}
	counter := decoderCounter[T]{d}
	switch {
	case d.seek != nil && native.backend.FrameCount != nil:
		return struct {
			*decodeCursor[T]
			decoderCounter[T]
			FrameSeeker
		}{d, counter, seeker}, nil
	case native.backend.FrameCount != nil:
		return struct {
			*decodeCursor[T]
			decoderCounter[T]
		}{d, counter}, nil
	case d.seek != nil:
		return struct {
			*decodeCursor[T]
			FrameSeeker
		}{d, seeker}, nil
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

func nativeBlockReader[T Sample](native *registeredDecoder, encoding Encoding) func() (Buffer[T], error) {
	input := native.backend.Format.Encoding
	conversion := newPCMConversion(input, encoding)
	var buffer Buffer[T]
	return func() (Buffer[T], error) {
		block, err := native.NextBlock()
		frames := framesInBlock(block)
		if frames == 0 {
			return nil, err
		}
		if input == encoding {
			if raw, ok := block.(Buffer[T]); ok {
				return raw, err
			}
		}
		channels := len(native.backend.Format.Layout)
		if buffer == nil {
			buffer = make(Buffer[T], channels)
		}
		for ch := range buffer {
			if cap(buffer[ch]) < frames {
				buffer[ch] = make([]T, frames)
			}
			out := buffer[ch][:frames]
			switch block := block.(type) {
			case Buffer[float32]:
				copyPCM[T, float32](out, block[ch], conversion)
			case Buffer[float64]:
				copyPCM[T, float64](out, block[ch], conversion)
			case Buffer[int32]:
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

func bufferedBlockReader[T Sample](source Source[T]) func() (Buffer[T], error) {
	const frames = 1024
	buffer := planarBuffer[T](len(source.PCMFormat().Layout), frames)
	view := make(Buffer[T], len(buffer))
	return func() (Buffer[T], error) {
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

func (d *decodeCursor[T]) PCMFormat() Format        { return d.format.Clone() }
func (d *decodeCursor[T]) Metadata() tag.Metadata   { return d.metadata }
func (d *decodeCursor[T]) RegisteredFormat() string { return d.native.name }
func (d *decodeCursor[T]) TakeMetadataUpdates() []tag.Update {
	updates := d.updates
	d.updates = nil
	return updates
}

func (d *decodeCursor[T]) Close() error {
	if d.read == nil {
		return nil
	}
	d.read, d.block, d.view = nil, nil, nil
	return d.native.Close()
}

func (d *decodeCursor[T]) ReadFrames(dst Buffer[T]) (int, error) {
	frames := dst.Frames()
	if !validPlanes(dst, len(d.format.Layout), frames) {
		return 0, fmt.Errorf("%w: decoder requires equally sized output planes in channel order", ErrFormat)
	}
	written := 0
	for written < frames {
		if err := d.fill(); err != nil {
			return written, err
		}
		n := min(frames-written, len(d.block[0])-d.offset)
		for ch := range dst {
			copy(dst[ch][written:written+n], d.block[ch][d.offset:d.offset+n])
		}
		written += n
		d.advance(n)
	}
	return written, nil
}

func (d *decodeCursor[T]) NextBlock() (Buffer[T], error) {
	if err := d.fill(); err != nil {
		return nil, err
	}
	remaining := d.block
	if d.offset != 0 {
		if d.view == nil {
			d.view = make(Buffer[T], len(d.block))
		}
		for ch := range d.view {
			d.view[ch] = d.block[ch][d.offset:len(d.block[ch]):len(d.block[ch])]
		}
		remaining = d.view
	}
	d.advance(len(remaining[0]))
	return remaining, nil
}

func (d *decodeCursor[T]) fill() error {
	if d.read == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if len(d.block) != 0 {
		return nil
	}
	if d.terminal != nil {
		return d.terminal
	}
	block, err := d.read()
	if canceled := d.ctx.Err(); canceled != nil {
		return canceled
	}
	if len(block) == 0 && err == nil {
		err = io.ErrNoProgress
	}
	d.block, d.terminal = block, err
	if take := d.native.backend.TakeMetadataUpdates; take != nil {
		for _, update := range take() {
			if frame, ok := convertFrame(update.Frame, d.native.backend.Format.RateHz, d.format.RateHz); ok {
				update.Frame = frame
				d.pending = append(d.pending, update)
			}
		}
	}
	if len(block) == 0 {
		d.advance(0)
		return err
	}
	return nil
}

func (d *decodeCursor[T]) advance(n int) {
	d.frames += int64(n)
	d.offset += n
	if len(d.block) != 0 && d.offset == len(d.block[0]) {
		d.block, d.offset = nil, 0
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

func (c decoderCounter[T]) Duration() (time.Duration, bool) {
	frames, known := c.FrameCount()
	if !known {
		return 0, false
	}
	return TimeAtFrame(frames, c.cursor.format.RateHz)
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
		return fmt.Errorf("audio: invalid seek frame %d", frame)
	}
	var terminal error
	if count, known := (decoderCounter[T]{d}).FrameCount(); known {
		if frame > count {
			return fmt.Errorf("audio: invalid seek frame %d beyond %d", frame, count)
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
	d.offset, d.block, d.view = 0, nil, nil
	if readMetadata := d.native.backend.Metadata; readMetadata != nil {
		d.metadata = readMetadata()
	}
	if take := d.native.backend.TakeMetadataUpdates; take != nil {
		_ = take()
	}
	d.updates = []tag.Update{{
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
