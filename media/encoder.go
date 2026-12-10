package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"

	"github.com/BeatGlow/audio"
)

// encodeBackend is the lifecycle of one open stream. It also implements
// encodeStream for the sample type of its configured PCM format.
type encodeBackend interface {
	// Finish writes pending data and finalizes the stream.
	Finish() error
	// Release frees resources without writing output.
	Release() error
}

// encodeStream is the typed PCM input of a backend: int32 for signed PCM,
// uint32 for unsigned PCM, float32 or float64 at the configured width.
type encodeStream[T audio.Sample] interface {
	encodeBackend
	WriteFrames(audio.Buffer[T]) (int, error)
}

// encoder enforces the writing lifecycle for one stream: format checks,
// declared frame counts, short writes and a stored terminal error.
type encoder[T audio.Sample] struct {
	ctx        context.Context
	pcm        audio.Format
	write      func(audio.Buffer[T]) (int, error)
	valid      func(audio.Buffer[T]) bool
	view       audio.Buffer[T] // Plane headers of a partial batch, reused between calls.
	finish     func() error
	release    func() error
	frames     int64
	expected   int64 // -1 when no count was declared.
	result     error
	releaseErr error
	aborted    bool
}

// newEncoder validates pcm, then opens the backend through open with a
// destination that checks ctx before each write and seek. frames is -1 when
// no count was declared.
func newEncoder[T audio.Sample](
	ctx context.Context, w io.Writer, pcm audio.Format, frames int64,
	open func(context.Context, io.Writer) (encodeBackend, error),
) (*encoder[T], error) {
	if err := audio.ValidateFormat[T](pcm); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wrapped := encoderWriter{ctx: ctx, writer: w}
	var dst io.Writer = wrapped
	if seeker, ok := w.(io.WriteSeeker); ok {
		dst = encoderWriteSeeker{encoderWriter: wrapped, seeker: seeker}
	}
	backend, err := open(ctx, dst)
	if err != nil {
		return nil, err
	}
	if isNil(backend) {
		return nil, errors.New("media: encoder returned a nil backend")
	}
	write := encoderFrameWriter[T](pcm.Encoding, backend)
	if write == nil {
		err = fmt.Errorf("%w: backend does not accept %+v", audio.ErrFormat, pcm.Encoding)
		return nil, joinEncodeError(err, backend.Release())
	}
	if err := ctx.Err(); err != nil {
		return nil, joinEncodeError(err, backend.Release())
	}
	return &encoder[T]{
		ctx:      ctx,
		pcm:      pcm.Clone(),
		write:    write,
		valid:    encoderFrameValidator[T](pcm.Encoding),
		finish:   backend.Finish,
		release:  backend.Release,
		expected: frames,
	}, nil
}

// PCMFormat returns an independent copy of the accepted PCM format.
func (e *encoder[T]) PCMFormat() audio.Format { return e.pcm.Clone() }

// WriteFrames consumes read-only channel planes and returns the accepted frame
// count. After a short write with a nil error, retry the unwritten suffix.
// Format and declared-count errors from the input can be corrected and retried.
func (e *encoder[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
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
		return 0, fmt.Errorf("%w: encoder requires equal-sized input planes in channel order", audio.ErrFormat)
	}
	limit := int64(math.MaxInt64)
	if e.expected >= 0 {
		limit = e.expected
	}
	if int64(frames) > limit-e.frames {
		return 0, fmt.Errorf("%w: write exceeds the remaining input frames", ErrFrameCount)
	}

	batchSize := max(1, 8192/len(src))
	written := 0
	for written < frames {
		if err := e.ctx.Err(); err != nil {
			return written, e.stop(err)
		}
		count := min(frames-written, batchSize)
		batch := src
		if count != frames {
			if e.view == nil {
				e.view = make(audio.Buffer[T], len(src))
			}
			for ch, plane := range src {
				e.view[ch] = plane[written : written+count : written+count]
			}
			batch = e.view
		}
		if e.valid != nil && !e.valid(batch) {
			return written, fmt.Errorf("%w: sample outside the declared bit depth", audio.ErrFormat)
		}
		n, err := e.write(batch)
		if n < 0 || n > count {
			badCount := fmt.Errorf("media: encoder returned %d frames for a %d-frame write", n, count)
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
func (e *encoder[T]) Close() error {
	if e.release == nil {
		return e.result
	}
	if err := e.ctx.Err(); err != nil {
		return e.stop(err)
	}
	if e.expected >= 0 && e.frames != e.expected {
		return e.stop(fmt.Errorf("%w: wrote %d of %d frames", ErrFrameCount, e.frames, e.expected))
	}
	return e.stop(e.finish())
}

// Abort releases resources without finishing the stream. Repeated calls
// return the stored cleanup result. The destination remains open.
func (e *encoder[T]) Abort() error {
	if e.release != nil {
		e.aborted = true
		_ = e.stop(ErrAborted)
	}
	return e.releaseErr
}

func (e *encoder[T]) stop(err error) error {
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

func encoderFrameWriter[T audio.Sample](encoding audio.Encoding, backend encodeBackend) func(audio.Buffer[T]) (int, error) {
	switch encoding.Kind {
	case audio.SignedPCM:
		return adaptEncoderWrite[T, int32](backend)
	case audio.UnsignedPCM:
		return adaptEncoderWrite[T, uint32](backend)
	default:
		if encoding.Bits == 32 {
			return adaptEncoderWrite[T, float32](backend)
		}
		return adaptEncoderWrite[T, float64](backend)
	}
}

func adaptEncoderWrite[T, U audio.Sample](backend encodeBackend) func(audio.Buffer[T]) (int, error) {
	stream, ok := backend.(encodeStream[U])
	if !ok {
		return nil
	}
	write := stream.WriteFrames
	if direct, ok := any(write).(func(audio.Buffer[T]) (int, error)); ok {
		return direct
	}
	var samples []U
	var planes audio.Buffer[U]
	return func(src audio.Buffer[T]) (int, error) {
		frames := len(src[0])
		needed := frames * len(src)
		if cap(samples) < needed {
			samples = make([]U, needed)
		}
		if planes == nil {
			planes = make(audio.Buffer[U], len(src))
		}
		audio.BufferPlanes(planes, samples[:needed], frames, frames)
		for ch, plane := range src {
			for i, value := range plane {
				planes[ch][i] = U(value)
			}
		}
		return write(planes)
	}
}

func encoderFrameValidator[T audio.Sample](encoding audio.Encoding) func(audio.Buffer[T]) bool {
	if encoding.Bits == reflect.TypeFor[T]().Bits() {
		return nil
	}
	if fast := fastFrameValidator[T](encoding); fast != nil {
		return fast
	}
	if encoding.Kind == audio.SignedPCM {
		limit := int64(1) << (encoding.Bits - 1)
		return func(planes audio.Buffer[T]) bool {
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
	return func(planes audio.Buffer[T]) bool {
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

// fastFrameValidator checks int32 and uint32 planes below 32 bits without
// branches. It ORs the offset samples together and tests the bits above the
// depth once per plane. It returns nil for any other sample type or depth.
func fastFrameValidator[T audio.Sample](encoding audio.Encoding) func(audio.Buffer[T]) bool {
	bits := encoding.Bits
	if bits < 1 || bits > 31 {
		return nil
	}
	var zero T
	switch any(zero).(type) {
	case int32:
		if encoding.Kind != audio.SignedPCM {
			return nil
		}
		half := uint32(1) << (bits - 1)
		return func(planes audio.Buffer[T]) bool {
			planes32, _ := any(planes).(audio.Buffer[int32])
			return orBelow(planes32, half, uint(bits))
		}
	case uint32:
		if encoding.Kind == audio.SignedPCM {
			return nil
		}
		return func(planes audio.Buffer[T]) bool {
			planes32, _ := any(planes).(audio.Buffer[uint32])
			return orBelow(planes32, 0, uint(bits))
		}
	}
	return nil
}

// orBelow reports whether every sample plus offset has no bit at or above
// bits. The offset moves the signed range to start at zero.
func orBelow[S int32 | uint32](planes audio.Buffer[S], offset uint32, bits uint) bool {
	var acc uint32
	for _, plane := range planes {
		var a, b, c, d uint32
		for len(plane) >= 4 {
			p := plane[:4:4]
			a |= uint32(p[0]) + offset
			b |= uint32(p[1]) + offset
			c |= uint32(p[2]) + offset
			d |= uint32(p[3]) + offset
			plane = plane[4:]
		}
		for _, v := range plane {
			a |= uint32(v) + offset
		}
		acc |= a | b | c | d
	}
	return acc>>bits == 0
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
		badCount := fmt.Errorf("media: invalid encoder byte write count %d", n)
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

// validPlanes reports whether planes has one plane per channel, each frames
// long.
func validPlanes[T audio.Sample](planes audio.Buffer[T], channels, frames int) bool {
	if len(planes) != channels {
		return false
	}
	for _, plane := range planes {
		if len(plane) != frames {
			return false
		}
	}
	return true
}
