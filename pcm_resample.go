package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"

	"github.com/BeatGlow/audio/dsp"
)

const resampleBlockFrames = 256

type resampleSource[T Sample] struct {
	source   Source[T]
	format   Format
	input    Buffer[T]
	inStart  int
	inEnd    int
	outStart int
	outEnd   int
	pending  error

	decimator *dsp.Decimator
	stereoIn  []dsp.Stereo
	stereoOut []dsp.Stereo

	resampler *dsp.PlanarResampler
	planarIn  Buffer[float64]
	inputView Buffer[float64]
	planarOut Buffer[float64]
	scale     float64
	center    float64
}

// ResampleSource changes a source's sample rate while preserving its channel
// order and encoding. It returns the original source when rates already match.
// For a source with N input frames, the adapter emits ceil(N*outputHz/inputHz)
// frames. The causal filter starts with silent history, delays the signal by
// half its filter length in input frames, and does not append a filter tail.
// The adapter preserves advertised media duration. A source with exact frame
// seeking retains that capability at the new rate. The caller owns the source
// and must read it exclusively through the adapter while resampling.
// If a context-aware read is canceled,
// the next read can resume with a fresh context and retain buffered PCM.
func ResampleSource[T Sample](source Source[T], outputHz int) (Source[T], error) {
	if source == nil {
		return nil, errors.New("PCM resampler requires a source")
	}
	format := source.PCMFormat()
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if outputHz <= 0 {
		return nil, fmt.Errorf("%w: invalid resampling rate %d", ErrFormat, outputHz)
	}
	inputHz := format.RateHz
	if inputHz == outputHz {
		return source, nil
	}
	format = format.Clone()
	format.RateHz = outputHz
	channels := len(format.Layout)
	if channels > math.MaxInt/(resampleBlockFrames*8) {
		return nil, fmt.Errorf("%w: resampling block too large", ErrFormat)
	}

	// Preserve 20 kHz when the lower rate is 44.1 kHz, scaling the
	// passband proportionally at other rates.
	lowerRate := min(inputHz, outputHz)
	passbandHz := lowerRate/441*200 + lowerRate%441*200/441
	s := &resampleSource[T]{
		source: source,
		format: format,
	}
	if inputHz > outputHz && channels == 2 && format.Encoding.Kind == FloatPCM && format.Encoding.Bits == 32 {
		s.decimator, _ = dsp.NewDecimator(dsp.DecimationProfile{
			InputHz:    inputHz,
			OutputHz:   outputHz,
			PassbandHz: passbandHz,
		})
	}
	if s.decimator != nil {
		s.stereoIn = make([]dsp.Stereo, resampleBlockFrames)
		s.stereoOut = make([]dsp.Stereo, resampleBlockFrames)
	} else {
		resampler, err := dsp.NewPlanarResampler(inputHz, outputHz, passbandHz, channels)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		s.resampler = resampler
		s.planarIn = newResampleBuffer[float64](channels)
		s.inputView = make(Buffer[float64], channels)
		s.planarOut = newResampleBuffer[float64](channels)
		if format.Encoding.Kind != FloatPCM {
			s.scale = math.Ldexp(1, format.Encoding.Bits-1)
			if format.Encoding.Kind == UnsignedPCM {
				s.center = s.scale
			}
		}
	}
	s.input = newResampleBuffer[T](channels)
	adapted := preserveSourceCapabilities(s, source, false)
	seeker, ok := source.(FrameSeeker)
	if !ok {
		return adapted, nil
	}
	seekable := resampleSeeker[T]{
		s,
		seeker,
	}
	duration, reports := adapted.(DurationSource)
	contextual, readsContext := adapted.(ContextSource[T])
	switch {
	case readsContext && reports:
		return struct {
			ContextSource[T]
			DurationSource
			FrameSeeker
		}{
			contextual,
			duration,
			seekable,
		}, nil
	case readsContext:
		return struct {
			ContextSource[T]
			FrameSeeker
		}{
			contextual,
			seekable,
		}, nil
	case reports:
		return struct {
			Source[T]
			DurationSource
			FrameSeeker
		}{
			adapted,
			duration,
			seekable,
		}, nil
	default:
		return struct {
			Source[T]
			FrameSeeker
		}{
			adapted,
			seekable,
		}, nil
	}
}

type resampleSeeker[T Sample] struct {
	source *resampleSource[T]
	native FrameSeeker
}

func (s resampleSeeker[T]) SeekFrame(frame int64) error {
	var err error
	if s.source.decimator != nil {
		err = s.source.decimator.SeekFrame(frame, s.native.SeekFrame)
	} else {
		err = s.source.resampler.SeekFrame(frame, s.native.SeekFrame)
	}
	if err != nil {
		return err
	}
	s.source.inStart, s.source.inEnd = 0, 0
	s.source.outStart, s.source.outEnd, s.source.pending = 0, 0, nil
	return nil
}

func newResampleBuffer[T Sample](channels int) Buffer[T] {
	buffer := make(Buffer[T], channels)
	data := make([]T, channels*resampleBlockFrames)
	for ch := range buffer {
		start := ch * resampleBlockFrames
		end := start + resampleBlockFrames
		buffer[ch] = data[start:end:end]
	}
	return buffer
}

func (s *resampleSource[T]) PCMFormat() Format { return s.format.Clone() }

func (s *resampleSource[T]) ReadFrames(dst Buffer[T]) (int, error) {
	return s.readFrames(context.Background(), dst, s.source.ReadFrames)
}

func (s *resampleSource[T]) readFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	return s.readFrames(ctx, dst, func(buffer Buffer[T]) (int, error) {
		return readSource(ctx, s.source, buffer)
	})
}

func (s *resampleSource[T]) readFrames(ctx context.Context, dst Buffer[T], readFrames func(Buffer[T]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: resampling buffer has wrong channel count", ErrFormat)
	}
	frames := dst.Samples()
	written := 0
	for written < frames {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		if s.outStart == s.outEnd {
			if err := s.nextOutput(ctx, readFrames); err != nil {
				return written, err
			}
		}
		count := min(frames-written, s.outEnd-s.outStart)
		s.copyOutput(dst, written, count)
		s.outStart += count
		written += count
	}
	return written, ctx.Err()
}

func (s *resampleSource[T]) nextOutput(ctx context.Context, readFrames func(Buffer[T]) (int, error)) error {
	s.outStart, s.outEnd = 0, 0
	for s.outEnd == 0 {
		if s.decimator != nil {
			s.outEnd = s.decimator.Process(s.stereoOut, s.stereoIn[s.inStart:s.inEnd])
			s.inStart = s.inEnd
		} else {
			for ch := range s.inputView {
				s.inputView[ch] = s.planarIn[ch][s.inStart:s.inEnd]
			}
			written, consumed, err := s.resampler.Process(s.planarOut, s.inputView)
			if err != nil {
				return err
			}
			s.inStart += consumed
			s.outEnd = written
		}
		if s.outEnd == 0 {
			if err := s.readInput(ctx, readFrames); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *resampleSource[T]) readInput(ctx context.Context, readFrames func(Buffer[T]) (int, error)) error {
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if s.pending != nil {
		err := s.pending
		if !errors.Is(err, io.EOF) {
			s.pending = nil
		}
		return err
	}
	n, err := readFrames(s.input)
	if n < 0 || n > resampleBlockFrames {
		return fmt.Errorf("%w: invalid resampling source frame count %d", ErrFormat, n)
	}
	canceled := ctx.Err()
	if canceled != nil {
		// Ignore the interrupted read's EOF or context error. Keep any
		// transport failure queued until the caller drains the valid PCM.
		err, _ = retainReadFailure(err, canceled, context.Cause(ctx))
		if n == 0 {
			s.pending = err
			return canceled
		}
	}
	if n == 0 {
		if err == nil {
			err = io.ErrNoProgress
		}
		if errors.Is(err, io.EOF) {
			s.pending = err
		}
		return err
	}
	s.inStart, s.inEnd, s.pending = 0, n, err
	if s.decimator != nil {
		left, right := s.input[0][:n], s.input[1][:n]
		for i := range left {
			s.stereoIn[i] = dsp.Stereo{float32(left[i]), float32(right[i])}
		}
	} else {
		for ch, src := range s.input {
			plane := s.planarIn[ch][:n]
			for i, sample := range src[:n] {
				plane[i] = float64(sample) - s.center
			}
		}
	}
	return nil
}

// retainReadFailure removes errors from the interrupted operation while
// keeping independent failures. An unchanged error keeps its original wrappers.
func retainReadFailure(err, canceled, cause error) (remaining error, changed bool) {
	if err == nil {
		return nil, false
	}
	// The cause itself can be joined. A join that merely contains it
	// still needs to be examined for independent failures.
	if reflect.ValueOf(err).Comparable() && err == cause {
		return nil, true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var failures []error
		for _, child := range joined.Unwrap() {
			remaining, removed := retainReadFailure(child, canceled, cause)
			changed = changed || removed
			if remaining != nil {
				failures = append(failures, remaining)
			}
		}
		if !changed {
			return err, false
		}
		if len(failures) == 1 {
			return failures[0], true
		}
		return errors.Join(failures...), true
	}
	if child := errors.Unwrap(err); child != nil {
		if remaining, changed := retainReadFailure(child, canceled, cause); changed {
			return remaining, true
		}
	}
	if errors.Is(err, canceled) || errors.Is(err, cause) || errors.Is(err, io.EOF) {
		return nil, true
	}
	return err, false
}

func (s *resampleSource[T]) copyOutput(dst Buffer[T], start, count int) {
	end := start + count
	if s.decimator != nil {
		left, right := dst[0][start:end], dst[1][start:end]
		for i, frame := range s.stereoOut[s.outStart : s.outStart+count] {
			left[i], right[i] = T(frame[0]), T(frame[1])
		}
		return
	}
	for ch, plane := range dst {
		output := plane[start:end]
		samples := s.planarOut[ch][s.outStart : s.outStart+count]
		if s.scale == 0 {
			for i, sample := range samples {
				output[i] = T(sample)
			}
		} else {
			for i, sample := range samples {
				output[i] = T(roundPCM(sample, s.scale, s.center))
			}
		}
	}
}
