package pcm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
)

type channelSource[T audio.Sample] struct {
	input         sourceRead[T]
	format        audio.PCMFormat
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
func MapChannels[T audio.Sample](source audio.Source[T], output audio.ChannelLayout, matrix [][]float64) (audio.Source[T], error) {
	if source == nil {
		return nil, errors.New("PCM channel mapping requires a source")
	}
	format := source.PCMFormat()
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	inputChannels := len(format.Layout)
	identity := slices.Equal(format.Layout, output)
	format.Layout = output
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	if len(matrix) != len(output) {
		return nil, fmt.Errorf("%w: channel matrix needs %d rows", audio.ErrPCMFormat, len(output))
	}
	terms := make([][]channelTerm, len(matrix))
	for row, gains := range matrix {
		if len(gains) != inputChannels {
			return nil, fmt.Errorf("%w: channel matrix row %d needs %d gains", audio.ErrPCMFormat, row, inputChannels)
		}
		for col, gain := range gains {
			if math.IsNaN(gain) || math.IsInf(gain, 0) {
				return nil, fmt.Errorf("%w: channel matrix gain [%d][%d] must be finite", audio.ErrPCMFormat, row, col)
			}
			if gain != 0 {
				terms[row] = append(terms[row], channelTerm{channel: col, gain: gain})
			}
		}
		identity = identity && len(terms[row]) == 1 && terms[row][0] == (channelTerm{row, 1})
	}
	if identity {
		return source, nil
	}

	center, scale := pcmLevel(format.Encoding)
	adapter := &channelSource[T]{
		input: newSourceRead(source, inputChannels), format: format.Clone(), matrix: terms,
		center: center, scale: scale,
	}
	return preserveSourceCapabilities(adapter, source, true), nil
}

func (s *channelSource[T]) PCMFormat() audio.PCMFormat { return s.format.Clone() }

func (s *channelSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	return s.readFrames(dst, s.input.source.ReadFrames)
}

func (s *channelSource[T]) readFramesContext(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	return s.readFrames(dst, func(buffer audio.Buffer[T]) (int, error) {
		return readSource(ctx, s.input.source, buffer)
	})
}

func (s *channelSource[T]) readFrames(dst audio.Buffer[T], readFrames func(audio.Buffer[T]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: PCM channel mapping buffer has wrong channel count", audio.ErrPCMFormat)
	}
	n, err := s.input.read(dst.Samples(), readFrames)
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
	case s.format.Encoding.Kind == audio.FloatPCM:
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
