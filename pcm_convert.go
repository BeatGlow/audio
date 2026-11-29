package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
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
		return nil, errors.New("PCM conversion requires a source")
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
	return preserveSourceCapabilities(adapter, source, true), nil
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
	n, err := s.input.read(dst.Samples(), readFrames)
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
			dst[i] = To((float64(From(sample)) - c.inputCenter) * c.scale)
		}
	case c.input.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(roundPCM(float64(sample)*c.scale, c.outputScale, c.outputCenter))
		}
	default:
		for i, sample := range src {
			value := (float64(From(sample)) - c.inputCenter) * c.scale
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
