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

// resampleAttenuationDB is the stopband attenuation of the resampling filter.
const resampleAttenuationDB = 145

type resampleSource[T Sample] struct {
	source   Source[T]
	format   Format
	input    Buffer[T]
	inStart  int
	inEnd    int
	outStart int
	outEnd   int
	pending  error

	resampler *dsp.PlanarResampler
	planarIn  Buffer[float64]
	inputView Buffer[float64]
	planarOut Buffer[float64]
	scale     float64
	center    float64
}

// ResampleSource changes a source's sample rate while preserving its channel
// order and encoding. It returns the original source when rates already match.
// For a source with N input frames, the adapter emits ceil(N*outputRateHz/inputRateHz)
// frames. The causal linear-phase filter starts with silent history, delays
// the signal by half its length in input frames, and does not append a filter
// tail. The filter is a Kaiser-windowed sinc that is flat to within 0.001 dB up
// to 20 kHz when the lower rate is 44.1 kHz and to the same fraction of the
// lower rate otherwise, falls through its -3 dB point near 20.9 kHz at 44.1 kHz,
// and attenuates by at least 145 dB from the lower Nyquist frequency up. A
// ratio of 2 or more runs in two stages through one and a half times the
// lower rate. The delay is about 2.3 to 2.6 ms at a lower rate of 44.1 kHz,
// for example 112 1/3 input frames for 44.1 to 192 kHz and 486 62/63 for
// 192 to 44.1 kHz, and scales in inverse proportion to the lower rate.
// [ResampleDelayRat] reports it exactly for a pair of rates, and
// [ResampleDelay] rounded to a whole frame.
// Frame starts are aligned: output frame k is computed at input frame
// position k*inputRateHz/outputRateHz, so frame 0 of both lies at time zero,
// and the result is then delayed by the filter. This differs from [Chain],
// which places each sample at the centre of its frame.
// The adapter preserves advertised media duration. A source with exact frame
// seeking retains that capability at the new rate. The caller owns the source
// and must read it exclusively through the adapter while resampling.
// If a context-aware read is canceled,
// the next read can resume with a fresh context and retain buffered PCM.
func ResampleSource[T Sample](source Source[T], outputRateHz int) (Source[T], error) {
	if source != nil && source.PCMFormat().RateHz == outputRateHz {
		if err := ValidateFormat[T](source.PCMFormat()); err != nil {
			return nil, err
		}
		return source, nil
	}
	return ResampleSourceWith(source, outputRateHz, ResampleOptions{})
}

// ResampleOptions configures [ResampleSourceWith].
type ResampleOptions struct {
	// OffsetNum/OffsetDen is the input time of output frame 0, in input
	// frames: output frame k lies at that time plus k*inputRateHz/outputRateHz,
	// before the delay of the filter. The offset must not be negative, and
	// OffsetDen must lie between 1 and 2^32. Zero for both means no offset.
	OffsetNum, OffsetDen int64
}

// ResampleSourceWith is [ResampleSource] with options. An offset of n/d input
// frames moves every output frame by exactly that time, so a stream can start
// between the frames of the output grid. Images, gain and delay stay those of
// ResampleSource, and the adapter emits the output frames whose input time
// lies before the end of the input: ceil((N-offset)*outputRateHz/inputRateHz)
// for N input frames.
//
// Unlike ResampleSource, it filters at equal rates too, so a fractional
// offset applies there as well and every stream has the delay that
// [ResampleDelayRat] reports.
func ResampleSourceWith[T Sample](source Source[T], outputRateHz int, options ResampleOptions) (Source[T], error) {
	if source == nil {
		return nil, errors.New("audio: PCM resampler requires a source")
	}
	format := source.PCMFormat()
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if outputRateHz <= 0 {
		return nil, fmt.Errorf("%w: invalid resampling rate %d", ErrFormat, outputRateHz)
	}
	offsetNum, offsetDen := options.OffsetNum, options.OffsetDen
	if offsetNum == 0 && offsetDen == 0 {
		offsetDen = 1
	}
	inputRateHz := format.RateHz
	format = format.Clone()
	format.RateHz = outputRateHz
	channels := len(format.Layout)
	if channels > math.MaxInt/(resampleBlockFrames*8) {
		return nil, fmt.Errorf("%w: resampling block too large", ErrFormat)
	}

	passbandHz := resamplePassbandHz(inputRateHz, outputRateHz)
	s := &resampleSource[T]{
		source: source,
		format: format,
	}
	resampler, err := dsp.NewKaiserPlanarResamplerAt(inputRateHz, outputRateHz, passbandHz, channels, resampleAttenuationDB, offsetNum, offsetDen)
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
	s.input = newResampleBuffer[T](channels)
	var seeker FrameSeeker
	if native, ok := source.(FrameSeeker); ok {
		seeker = resampleSeeker[T]{source: s, native: native}
	}
	return preserveSourceCapabilities(s, source, seeker), nil
}

// ResampleDelay returns the delay, in input frames, that [ResampleSource]
// adds when it converts inputRateHz to outputRateHz, rounded to a whole
// frame: an impulse at input frame n peaks at output time
// (n+delay)/inputRateHz. It returns 0 when the rates match, since
// ResampleSource then returns its source unchanged. [ResampleDelayRat]
// reports the exact delay.
func ResampleDelay(inputRateHz, outputRateHz int) (int, error) {
	if inputRateHz == outputRateHz && inputRateHz > 0 {
		return 0, nil
	}
	num, den, err := ResampleDelayRat(inputRateHz, outputRateHz)
	if err != nil {
		return 0, err
	}
	return int((num + den/2) / den), nil
}

// ResampleDelayRat returns the exact delay, in input frames, of
// [ResampleSource] and [ResampleSourceWith] as the fraction num/den in lowest
// terms. A ratio of 2 or more converts in two stages, and the delay of the
// second stage is a whole number of intermediate frames, which need not be a
// whole number of input frames: 44.1 kHz to 192 kHz is delayed by 337/3
// input frames. At equal rates it is the delay of the filter that
// ResampleSourceWith applies; ResampleSource adds none there.
func ResampleDelayRat(inputRateHz, outputRateHz int) (num, den int64, err error) {
	if inputRateHz <= 0 || outputRateHz <= 0 {
		return 0, 0, fmt.Errorf("%w: invalid resampling rates %d and %d", ErrFormat, inputRateHz, outputRateHz)
	}
	num, den, err = dsp.KaiserResamplerDelay(inputRateHz, outputRateHz, resamplePassbandHz(inputRateHz, outputRateHz), resampleAttenuationDB)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	return num, den, nil
}

// resamplePassbandHz preserves 20 kHz when the lower rate is 44.1 kHz and
// scales the passband in proportion at other rates.
func resamplePassbandHz(inputRateHz, outputRateHz int) int {
	lowerRate := min(inputRateHz, outputRateHz)
	return lowerRate/441*200 + lowerRate%441*200/441
}

type resampleSeeker[T Sample] struct {
	source *resampleSource[T]
	native FrameSeeker
}

func (s resampleSeeker[T]) SeekFrame(frame int64) error {
	if err := s.source.resampler.SeekFrame(frame, s.native.SeekFrame); err != nil {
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
	frames := dst.Frames()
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
		for ch := range s.inputView {
			s.inputView[ch] = s.planarIn[ch][s.inStart:s.inEnd]
		}
		written, consumed, err := s.resampler.Process(s.planarOut, s.inputView)
		if err != nil {
			return err
		}
		s.inStart += consumed
		s.outEnd = written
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
	for ch, src := range s.input {
		plane := s.planarIn[ch][:n]
		for i, sample := range src[:n] {
			plane[i] = float64(sample) - s.center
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
