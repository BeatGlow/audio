package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
)

type encodingSource[To, From Sample] struct {
	input  sourceRead[From]
	format Format
	pcm    pcmConversion
}

// ConvertSource presents source in encoding, keeping its sample rate and
// layout. Matching encodings and sample types return the validated source
// directly. The caller owns source and must read or seek it through the
// adapter while it is in use.
//
// Conversion centers unsigned PCM at its midpoint and scales integer PCM
// according to its valid bit depth. Integer output rounds to nearest, with
// ties away from zero, saturates to the valid range, and represents NaN as
// silence. Floating-point output is unclipped and keeps nonfinite values.
func ConvertSource[To, From Sample](source Source[From], encoding Encoding) (Source[To], error) {
	if source == nil {
		return nil, errors.New("audio: PCM conversion requires a source")
	}
	format := source.PCMFormat().Clone()
	if err := ValidateFormat[From](format); err != nil {
		return nil, err
	}
	input := format.Encoding
	format.Encoding = encoding
	if err := ValidateFormat[To](format); err != nil {
		return nil, err
	}
	if source, ok := any(source).(Source[To]); ok && input == encoding {
		return source, nil
	}

	adapter := &encodingSource[To, From]{
		input:  newSourceRead(source, len(format.Layout)),
		format: format,
		pcm:    newPCMConversion(input, encoding),
	}
	seeker, _ := source.(FrameSeeker)
	return preserveSourceCapabilities(adapter, source, seeker), nil
}

func (s *encodingSource[To, From]) PCMFormat() Format { return s.format.Clone() }

func (s *encodingSource[To, From]) ReadFrames(dst Buffer[To]) (int, error) {
	return s.readFrames(dst, s.input.source.ReadFrames)
}

func (s *encodingSource[To, From]) readFramesContext(ctx context.Context, dst Buffer[To]) (int, error) {
	return s.readFrames(dst, func(buffer Buffer[From]) (int, error) {
		return readSource(ctx, s.input.source, buffer)
	})
}

func (s *encodingSource[To, From]) readFrames(dst Buffer[To], readFrames func(Buffer[From]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: PCM conversion buffer has wrong channel count", ErrFormat)
	}
	n, err := s.input.read(dst.Frames(), readFrames)
	if n > 0 {
		for ch, plane := range dst {
			copyPCM[To, From](plane[:n], s.input.planes[ch][:n], s.pcm)
		}
	}
	return n, err
}

type pcmConversion struct {
	input, output             Encoding
	inputCenter               float64
	scale                     float64
	outputScale, outputCenter float64
}

func newPCMConversion(input, output Encoding) pcmConversion {
	inputCenter, inputScale := pcmLevel(input)
	outputCenter, outputScale := pcmLevel(output)
	return pcmConversion{
		input:        input,
		output:       output,
		inputCenter:  inputCenter,
		scale:        outputScale / inputScale,
		outputScale:  outputScale,
		outputCenter: outputCenter,
	}
}

func (c pcmConversion) scaleSample(value float64) float64 {
	return (value - c.inputCenter) * c.scale
}

// Stored is normally From. Native decoder blocks store unsigned codes in
// int32 planes, so their converter uses From=uint32 and Stored=int32.
func copyPCM[To, From, Stored Sample](dst []To, src []Stored, c pcmConversion) {
	switch {
	case c.input == c.output:
		if same, ok := any(src).([]To); ok {
			copy(dst, same)
			return
		}
		for i, sample := range src {
			dst[i] = To(From(sample))
		}
	case c.output.Kind == FloatPCM && c.input.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(sample)
		}
	case c.output.Kind == FloatPCM && c.input.Kind == SignedPCM:
		for i, sample := range src {
			dst[i] = To(float64(From(sample)) * c.scale)
		}
	case c.output.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(c.scaleSample(float64(From(sample))))
		}
	case c.input.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(roundPCM(float64(sample)*c.scale, c.outputScale, c.outputCenter))
		}
	default:
		for i, sample := range src {
			value := c.scaleSample(float64(From(sample)))
			dst[i] = To(roundPCM(value, c.outputScale, c.outputCenter))
		}
	}
}

func pcmLevel(encoding Encoding) (center, scale float64) {
	if encoding.Kind == FloatPCM {
		return 0, 1
	}
	scale = math.Ldexp(1, encoding.Bits-1)
	if encoding.Kind == UnsignedPCM {
		center = scale
	}
	return center, scale
}

func roundPCM(value, scale, center float64) float64 {
	if math.IsNaN(value) {
		return center
	}
	return min(max(math.Round(value), -scale), scale-1) + center
}

type channelSource[T Sample] struct {
	input         sourceRead[T]
	format        Format
	matrix        [][]channelTerm
	center, scale float64
}

type channelTerm struct {
	channel int
	gain    float64
}

// MapChannels presents source with the requested output layout and the same
// rate and encoding. Matrix rows correspond to output planes and columns to
// input planes, in their respective layout orders. Each output sample is the
// sum of its connected input samples multiplied by their gains. A zero gain
// disconnects that input, including any nonfinite samples it carries.
//
// Gains must be finite. Integer inputs are centered about their silence code;
// results round to nearest with ties away from zero, saturate, and encode NaN
// as silence. Floating-point mixes follow IEEE arithmetic without clipping.
//
// The caller owns source and must read or seek it through the adapter while
// it is in use. An identity map returns the validated source directly.
// Other maps retain their own copy of the layout and gains.
func MapChannels[T Sample](source Source[T], output Layout, matrix [][]float64) (Source[T], error) {
	if source == nil {
		return nil, errors.New("audio: PCM channel mapping requires a source")
	}
	format := source.PCMFormat()
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	inputChannels := len(format.Layout)
	identity := slices.Equal(format.Layout, output)
	format.Layout = output
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if len(matrix) != len(output) {
		return nil, fmt.Errorf("%w: channel matrix needs %d rows", ErrFormat, len(output))
	}
	terms := make([][]channelTerm, len(matrix))
	for row, gains := range matrix {
		if len(gains) != inputChannels {
			return nil, fmt.Errorf("%w: channel matrix row %d needs %d gains", ErrFormat, row, inputChannels)
		}
		for col, gain := range gains {
			if math.IsNaN(gain) || math.IsInf(gain, 0) {
				return nil, fmt.Errorf("%w: channel matrix gain [%d][%d] must be finite", ErrFormat, row, col)
			}
			if gain != 0 {
				terms[row] = append(terms[row], channelTerm{
					channel: col,
					gain:    gain,
				})
			}
		}
		identity = identity && len(terms[row]) == 1 && terms[row][0] == (channelTerm{
			row,
			1,
		})
	}
	if identity {
		return source, nil
	}

	center, scale := pcmLevel(format.Encoding)
	adapter := &channelSource[T]{
		input:  newSourceRead(source, inputChannels),
		format: format.Clone(),
		matrix: terms,
		center: center,
		scale:  scale,
	}
	seeker, _ := source.(FrameSeeker)
	return preserveSourceCapabilities(adapter, source, seeker), nil
}

func (s *channelSource[T]) PCMFormat() Format { return s.format.Clone() }

func (s *channelSource[T]) ReadFrames(dst Buffer[T]) (int, error) {
	return s.readFrames(dst, s.input.source.ReadFrames)
}

func (s *channelSource[T]) readFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	return s.readFrames(dst, func(buffer Buffer[T]) (int, error) {
		return readSource(ctx, s.input.source, buffer)
	})
}

func (s *channelSource[T]) readFrames(dst Buffer[T], readFrames func(Buffer[T]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: PCM channel mapping buffer has wrong channel count", ErrFormat)
	}
	n, err := s.input.read(dst.Frames(), readFrames)
	if n > 0 {
		for ch, plane := range dst {
			s.mix(plane[:n], s.matrix[ch])
		}
	}
	return n, err
}

func (s *channelSource[T]) mix(dst []T, terms []channelTerm) {
	switch {
	case len(terms) == 0:
		for i := range dst {
			dst[i] = T(s.center)
		}
	case len(terms) == 1 && terms[0].gain == 1:
		copy(dst, s.input.planes[terms[0].channel])
	case s.format.Encoding.Kind == FloatPCM:
		for i := range dst {
			var sum float64
			for _, term := range terms {
				sum += float64(s.input.planes[term.channel][i]) * term.gain
			}
			dst[i] = T(sum)
		}
	default:
		for i := range dst {
			var sum float64
			for _, term := range terms {
				sum += (float64(s.input.planes[term.channel][i]) - s.center) * term.gain
			}
			dst[i] = T(roundPCM(sum, s.scale, s.center))
		}
	}
}

type sourceRead[T Sample] struct {
	source Source[T]
	planes Buffer[T]
	data   []T
	stride int
}

func newSourceRead[T Sample](source Source[T], channels int) sourceRead[T] {
	const blockFrames = 1024
	const blockSamples = 8192
	frames := max(1, min(blockFrames, blockSamples/channels))
	return sourceRead[T]{
		source: source,
		planes: make(Buffer[T], channels),
		data:   make([]T, channels*frames),
		stride: frames,
	}
}

func (r *sourceRead[T]) read(frames int, readFrames func(Buffer[T]) (int, error)) (int, error) {
	if frames == 0 {
		return 0, nil
	}
	frames = min(frames, r.stride)
	for ch := range r.planes {
		start := ch * r.stride
		r.planes[ch] = r.data[start : start+frames : start+frames]
	}
	n, err := readFrames(r.planes)
	if n < 0 || n > frames {
		return 0, errors.New("audio: invalid PCM source frame count")
	}
	return n, err
}

func readSource[T Sample](ctx context.Context, source Source[T], dst Buffer[T]) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if source, ok := source.(ContextSource[T]); ok {
		return source.ReadFramesContext(ctx, dst)
	}
	return source.ReadFrames(dst)
}

type sourceAdapter[T Sample] interface {
	Source[T]
	readFramesContext(context.Context, Buffer[T]) (int, error)
}

type contextAdapter[T Sample] struct {
	sourceAdapter[T]
}

func (s contextAdapter[T]) ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, ErrNilContext
	}
	return s.readFramesContext(ctx, dst)
}

func preserveSourceCapabilities[T, U Sample](adapted sourceAdapter[T], upstream Source[U], seeker FrameSeeker) Source[T] {
	duration, reports := upstream.(DurationSource)
	seeks := seeker != nil
	if _, contextual := upstream.(ContextSource[U]); contextual {
		contextual := contextAdapter[T]{adapted}
		switch {
		case seeks && reports:
			return struct {
				ContextSource[T]
				FrameSeeker
				DurationSource
			}{
				contextual,
				seeker,
				duration,
			}
		case seeks:
			return struct {
				ContextSource[T]
				FrameSeeker
			}{
				contextual,
				seeker,
			}
		case reports:
			return struct {
				ContextSource[T]
				DurationSource
			}{
				contextual,
				duration,
			}
		default:
			return contextual
		}
	}
	switch {
	case seeks && reports:
		return struct {
			Source[T]
			FrameSeeker
			DurationSource
		}{
			adapted,
			seeker,
			duration,
		}
	case seeks:
		return struct {
			Source[T]
			FrameSeeker
		}{
			adapted,
			seeker,
		}
	case reports:
		return struct {
			Source[T]
			DurationSource
		}{
			adapted,
			duration,
		}
	default:
		return adapted
	}
}
