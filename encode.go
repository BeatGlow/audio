package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"

	"github.com/BeatGlow/audio/tag"
)

var (
	// ErrEncodeSeekRequired reports that the encoder needs working output seeks.
	ErrEncodeSeekRequired = errors.New("audio: encoder requires a seekable writer")

	// ErrEncodeFrameCount reports an invalid or unsatisfied encoder frame count.
	ErrEncodeFrameCount = errors.New("audio: invalid encoder frame count")

	// ErrUnsupportedEncodeOption reports a setting the encoder cannot apply.
	ErrUnsupportedEncodeOption = errors.New("audio: unsupported encoder option")

	// ErrEncoderAborted reports that the stream was aborted before finalization.
	ErrEncoderAborted = errors.New("audio: encoder aborted")
)

// EncoderSpec opens a single stream in a concrete codec and container.
// OpenEncoder must validate its configuration before writing output and
// release any resources it acquires if it returns an error. NewEncoder keeps
// ownership of the destination with the caller.
type EncoderSpec interface {
	OpenEncoder(context.Context, io.Writer, EncodeConfig) (EncodeBackend, error)
}

// OpenEncoderFunc opens a registered encoder and implements [EncoderSpec].
type OpenEncoderFunc func(context.Context, io.Writer, EncodeConfig) (EncodeBackend, error)

// OpenEncoder opens an encoder with the supplied destination and configuration.
func (f OpenEncoderFunc) OpenEncoder(ctx context.Context, dst io.Writer, config EncodeConfig) (EncodeBackend, error) {
	return f(ctx, dst, config)
}

// EncodeConfig holds the PCM format and options supplied to an EncoderSpec.
type EncodeConfig struct {
	pcm            Format
	frameCount     int64
	countKnown     bool
	metadata       tag.Metadata
	strictMetadata bool
}

// PCMFormat returns an independent copy of the input format.
func (c EncodeConfig) PCMFormat() Format { return c.pcm.Clone() }

// FrameCount reports the exact input frame count, if supplied.
func (c EncodeConfig) FrameCount() (int64, bool) { return c.frameCount, c.countKnown }

// Metadata returns the output metadata snapshot.
func (c EncodeConfig) Metadata() tag.Metadata { return c.metadata }

// StrictMetadata reports whether an unsupported metadata item must fail open.
func (c EncodeConfig) StrictMetadata() bool { return c.strictMetadata }

// EncodeOption configures a stream before the codec opens its destination.
type EncodeOption func(*EncodeConfig) error

// WithEncodeFrameCount declares the exact input frame count, including zero.
func WithEncodeFrameCount(frames int64) EncodeOption {
	return func(c *EncodeConfig) error {
		if frames < 0 {
			return fmt.Errorf("%w: %d", ErrEncodeFrameCount, frames)
		}
		c.frameCount, c.countKnown = frames, true
		return nil
	}
}

// WithEncodeMetadata sets the output metadata. The codec writes the fields
// and artwork it supports. Keep lazy artwork readable until NewEncoder returns.
func WithEncodeMetadata(metadata tag.Metadata) EncodeOption {
	return func(c *EncodeConfig) error {
		c.metadata = metadata
		return nil
	}
}

// WithStrictEncodeMetadata requires the codec to support every requested
// metadata item before opening artwork or writing output.
func WithStrictEncodeMetadata() EncodeOption {
	return func(c *EncodeConfig) error {
		c.strictMetadata = true
		return nil
	}
}

// EncodeBackend provides the lifecycle for one open stream. It must also
// implement EncodeStream with the sample type for its configured PCM format.
type EncodeBackend interface {
	// Finish writes pending data and finalizes the stream.
	Finish() error
	// Release frees resources without writing output.
	Release() error
}

// EncodeStream is the codec's typed PCM input. Use int32 for signed PCM,
// uint32 for unsigned PCM, and float32 or float64 at the configured width.
// Integer samples keep their right-justified codes. WriteFrames borrows
// read-only planes for the call and returns the accepted frame count.
type EncodeStream[T Sample] interface {
	EncodeBackend
	WriteFrames(Buffer[T]) (int, error)
}

// Encoder writes typed planar PCM to one encoded stream. Serialize its calls.
// The caller owns the destination and should check Close before using output.
type Encoder[T Sample] struct {
	ctx        context.Context
	pcm        Format
	write      func(Buffer[T]) (int, error)
	valid      func(Buffer[T]) bool
	finish     func() error
	release    func() error
	frames     int64
	expected   int64 // -1 when no count was declared.
	result     error
	releaseErr error
	aborted    bool
}

// NewEncoder opens codec at the current position of w. The format describes
// the PCM input exactly. The context is checked before writes and seeks, but
// the caller controls cancellation of an already blocked destination operation.
func NewEncoder[T Sample](
	ctx context.Context, w io.Writer, codec EncoderSpec, pcm Format, options ...EncodeOption,
) (*Encoder[T], error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if nilEncoderInput(w) || nilEncoderInput(codec) {
		return nil, errors.New("audio: encoder requires a writer and codec")
	}
	if err := ValidateFormat[T](pcm); err != nil {
		return nil, err
	}
	config := EncodeConfig{pcm: pcm.Clone()}
	for _, option := range options {
		if option == nil {
			return nil, errors.New("audio: nil encode option")
		}
		if err := option(&config); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wrapped := encoderWriter{ctx: ctx, writer: w}
	var dst io.Writer = wrapped
	if seeker, ok := w.(io.WriteSeeker); ok {
		dst = encoderWriteSeeker{encoderWriter: wrapped, seeker: seeker}
	}
	backend, err := codec.OpenEncoder(ctx, dst, config)
	if err != nil {
		return nil, fmt.Errorf("audio: open encoder %T: %w", codec, err)
	}
	if nilEncoderInput(backend) {
		return nil, fmt.Errorf("audio: encoder %T returned a nil backend", codec)
	}
	write := encoderFrameWriter[T](config.pcm.Encoding, backend)
	if write == nil {
		err = fmt.Errorf("%w: encoder %T returned a stream incompatible with %+v", ErrFormat, codec, pcm.Encoding)
		return nil, joinEncodeError(err, backend.Release())
	}
	if err := ctx.Err(); err != nil {
		return nil, joinEncodeError(err, backend.Release())
	}
	expected := int64(-1)
	if config.countKnown {
		expected = config.frameCount
	}
	return &Encoder[T]{
		ctx:      ctx,
		pcm:      config.pcm,
		write:    write,
		valid:    encoderFrameValidator[T](config.pcm.Encoding),
		finish:   backend.Finish,
		release:  backend.Release,
		expected: expected,
	}, nil
}

// PCMFormat returns an independent copy of the accepted PCM format.
func (e *Encoder[T]) PCMFormat() Format { return e.pcm.Clone() }

// WriteFrames consumes read-only channel planes and returns the accepted frame
// count. After a short write with a nil error, retry the unwritten suffix.
// Format and declared-count errors from the input can be corrected and retried.
func (e *Encoder[T]) WriteFrames(src Buffer[T]) (int, error) {
	if e.release == nil {
		if e.result != nil && !e.aborted {
			return 0, e.result
		}
		return 0, io.ErrClosedPipe
	}
	if err := e.ctx.Err(); err != nil {
		return 0, e.stop(err)
	}
	frames := src.Frames()
	if !validPlanes(src, len(e.pcm.Layout), frames) {
		return 0, fmt.Errorf("%w: encoder requires equal-sized input planes in channel order", ErrFormat)
	}
	limit := int64(math.MaxInt64)
	if e.expected >= 0 {
		limit = e.expected
	}
	if int64(frames) > limit-e.frames {
		return 0, fmt.Errorf("%w: write exceeds the remaining input frames", ErrEncodeFrameCount)
	}

	batchSize := max(1, 8192/len(src))
	var view Buffer[T]
	written := 0
	for written < frames {
		if err := e.ctx.Err(); err != nil {
			return written, e.stop(err)
		}
		count := min(frames-written, batchSize)
		batch := src
		if count != frames {
			if view == nil {
				view = make(Buffer[T], len(src))
			}
			for ch, plane := range src {
				view[ch] = plane[written : written+count : written+count]
			}
			batch = view
		}
		if e.valid != nil && !e.valid(batch) {
			return written, fmt.Errorf("%w: sample outside the declared bit depth", ErrFormat)
		}
		n, err := e.write(batch)
		if n < 0 || n > count {
			badCount := fmt.Errorf("audio: encoder returned %d frames for a %d-frame write", n, count)
			return written, e.stop(joinEncodeError(badCount, err))
		}
		e.frames += int64(n)
		written += n
		if err != nil {
			return written, e.stop(err)
		}
		if n == 0 {
			return written, e.stop(io.ErrNoProgress)
		}
		if n < count {
			break
		}
	}
	return written, nil
}

// Close finishes the stream and releases its resources. Repeated calls
// return the stored result. The destination remains open.
func (e *Encoder[T]) Close() error {
	if e.release == nil {
		return e.result
	}
	if err := e.ctx.Err(); err != nil {
		return e.stop(err)
	}
	if e.expected >= 0 && e.frames != e.expected {
		return e.stop(fmt.Errorf("%w: wrote %d of %d frames", ErrEncodeFrameCount, e.frames, e.expected))
	}
	return e.stop(e.finish())
}

// Abort releases resources without finishing the stream. Repeated calls
// return the stored cleanup result. The destination remains open.
func (e *Encoder[T]) Abort() error {
	if e.release != nil {
		e.aborted = true
		_ = e.stop(ErrEncoderAborted)
	}
	return e.releaseErr
}

func (e *Encoder[T]) stop(err error) error {
	release := e.release
	e.write, e.finish, e.release = nil, nil, nil
	e.releaseErr = release()
	e.result = joinEncodeError(err, e.releaseErr)
	return e.result
}

func joinEncodeError(err, other error) error {
	if other == nil {
		return err
	}
	if err == nil {
		return other
	}
	return errors.Join(err, other)
}

func nilEncoderInput(input any) bool {
	if input == nil {
		return true
	}
	value := reflect.ValueOf(input)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func encoderFrameWriter[T Sample](encoding Encoding, backend EncodeBackend) func(Buffer[T]) (int, error) {
	switch encoding.Kind {
	case SignedPCM:
		return adaptEncoderWrite[T, int32](backend)
	case UnsignedPCM:
		return adaptEncoderWrite[T, uint32](backend)
	default:
		if encoding.Bits == 32 {
			return adaptEncoderWrite[T, float32](backend)
		}
		return adaptEncoderWrite[T, float64](backend)
	}
}

func adaptEncoderWrite[T, U Sample](backend EncodeBackend) func(Buffer[T]) (int, error) {
	stream, ok := backend.(EncodeStream[U])
	if !ok {
		return nil
	}
	write := stream.WriteFrames
	if direct, ok := any(write).(func(Buffer[T]) (int, error)); ok {
		return direct
	}
	var samples []U
	var planes Buffer[U]
	return func(src Buffer[T]) (int, error) {
		frames := len(src[0])
		needed := frames * len(src)
		if cap(samples) < needed {
			samples = make([]U, needed)
		}
		if planes == nil {
			planes = make(Buffer[U], len(src))
		}
		BufferPlanes(planes, samples[:needed], frames, frames)
		for ch, plane := range src {
			for i, value := range plane {
				planes[ch][i] = U(value)
			}
		}
		return write(planes)
	}
}

func encoderFrameValidator[T Sample](encoding Encoding) func(Buffer[T]) bool {
	if encoding.Bits == reflect.TypeFor[T]().Bits() {
		return nil
	}
	if encoding.Kind == SignedPCM {
		limit := int64(1) << (encoding.Bits - 1)
		return func(planes Buffer[T]) bool {
			for _, plane := range planes {
				for _, sample := range plane {
					value := int64(sample)
					if value < -limit || value >= limit {
						return false
					}
				}
			}
			return true
		}
	}
	limit := uint64(1) << encoding.Bits
	return func(planes Buffer[T]) bool {
		for _, plane := range planes {
			for _, sample := range plane {
				if uint64(sample) >= limit {
					return false
				}
			}
		}
		return true
	}
}

type encoderWriter struct {
	ctx    context.Context
	writer io.Writer
}

func (w encoderWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.writer.Write(data)
	if n < 0 || n > len(data) {
		badCount := fmt.Errorf("audio: invalid encoder byte write count %d", n)
		return 0, joinEncodeError(badCount, err)
	}
	if n < len(data) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

type encoderWriteSeeker struct {
	encoderWriter
	seeker io.Seeker
}

func (w encoderWriteSeeker) Seek(offset int64, whence int) (int64, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.seeker.Seek(offset, whence)
}
