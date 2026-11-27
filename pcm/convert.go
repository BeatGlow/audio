package pcm

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

type encodingSource[To, From audio.Sample] struct {
	input  sourceRead[From]
	format audio.PCMFormat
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
func ConvertSource[To, From audio.Sample](source audio.Source[From], encoding audio.PCMEncoding) (audio.Source[To], error) {
	if source == nil {
		return nil, errors.New("PCM conversion requires a source")
	}
	format := source.PCMFormat().Clone()
	if err := audio.ValidatePCMFormat[From](format); err != nil {
		return nil, err
	}
	input := format.Encoding
	format.Encoding = encoding
	if err := audio.ValidatePCMFormat[To](format); err != nil {
		return nil, err
	}
	if source, ok := any(source).(audio.Source[To]); ok && input == encoding {
		return source, nil
	}

	adapter := &encodingSource[To, From]{
		input:  newSourceRead(source, len(format.Layout)),
		format: format,
		pcm:    newPCMConversion(input, encoding),
	}
	return preserveSourceCapabilities(adapter, source, true), nil
}

func (s *encodingSource[To, From]) PCMFormat() audio.PCMFormat { return s.format.Clone() }

func (s *encodingSource[To, From]) ReadFrames(dst audio.Buffer[To]) (int, error) {
	return s.readFrames(dst, s.input.source.ReadFrames)
}

func (s *encodingSource[To, From]) readFramesContext(ctx context.Context, dst audio.Buffer[To]) (int, error) {
	return s.readFrames(dst, func(buffer audio.Buffer[From]) (int, error) {
		return readSource(ctx, s.input.source, buffer)
	})
}

func (s *encodingSource[To, From]) readFrames(dst audio.Buffer[To], readFrames func(audio.Buffer[From]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: PCM conversion buffer has wrong channel count", audio.ErrPCMFormat)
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
	input, output             audio.PCMEncoding
	inputCenter               float64
	scale                     float64
	outputScale, outputCenter float64
}

func newPCMConversion(input, output audio.PCMEncoding) pcmConversion {
	inputCenter, inputScale := pcmLevel(input)
	outputCenter, outputScale := pcmLevel(output)
	return pcmConversion{
		input: input, output: output, inputCenter: inputCenter,
		scale: outputScale / inputScale, outputScale: outputScale, outputCenter: outputCenter,
	}
}

// Stored is normally From. Native decoder blocks store unsigned codes in
// int32 planes, so their converter uses From=uint32 and Stored=int32.
func copyPCM[To, From, Stored audio.Sample](dst []To, src []Stored, c pcmConversion) {
	switch {
	case c.input == c.output:
		if same, ok := any(src).([]To); ok {
			copy(dst, same)
			return
		}
		for i, sample := range src {
			dst[i] = To(From(sample))
		}
	case c.output.Kind == audio.FloatPCM && c.input.Kind == audio.FloatPCM:
		for i, sample := range src {
			dst[i] = To(sample)
		}
	case c.output.Kind == audio.FloatPCM && c.input.Kind == audio.SignedPCM:
		for i, sample := range src {
			dst[i] = To(float64(From(sample)) * c.scale)
		}
	case c.output.Kind == audio.FloatPCM:
		for i, sample := range src {
			dst[i] = To((float64(From(sample)) - c.inputCenter) * c.scale)
		}
	case c.input.Kind == audio.FloatPCM:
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

func pcmLevel(encoding audio.PCMEncoding) (center, scale float64) {
	if encoding.Kind == audio.FloatPCM {
		return 0, 1
	}
	scale = math.Ldexp(1, encoding.Bits-1)
	if encoding.Kind == audio.UnsignedPCM {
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
