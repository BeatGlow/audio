package synth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/BeatGlow/audio"
)

// PCMFileOptions sets the root tuning, envelopes, and optional source-frame
// loops of a decoded PCM clip.
type PCMFileOptions struct {
	RootHz                               float64
	Envelope, PanEnvelope, PitchEnvelope Envelope
	Loop, SustainLoop                    *SampleLoop
}

// LoadPCMInstrument decodes a mono or front-stereo audio file into a reusable
// PCM instrument. It loads the entire clip into memory and closes the file
// and decoder before returning.
func LoadPCMInstrument[T audio.Sample](
	ctx context.Context, path string, options PCMFileOptions,
) (instrument *PCMInstrument[T, float64], err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !positiveFinite(options.RootHz) {
		return nil, errors.New("PCM instrument root frequency must be finite and positive")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			instrument, err = nil, errors.Join(err, closeErr)
		}
	}()
	decoder, err := audio.NewDecoderContext[float64](ctx, file, nil, audio.WithBlockConversion())
	if err != nil {
		return nil, fmt.Errorf("open PCM instrument %q: %w", path, err)
	}
	defer func() {
		if closeErr := decoder.Close(); closeErr != nil {
			instrument, err = nil, errors.Join(err, closeErr)
		}
	}()
	src, err := audio.SourceFromDecoder[float64](decoder, audio.Encoding{
		Kind: audio.FloatPCM,
		Bits: 64,
	})
	if err != nil {
		return nil, err
	}
	format := src.PCMFormat()
	if _, err := frontLeftChannel(format.Layout); err != nil {
		return nil, err
	}

	samples := make(audio.Buffer[float64], len(format.Layout))
	scratch := make(audio.Buffer[float64], len(format.Layout))
	for i := range scratch {
		scratch[i] = make([]float64, 4096)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := src.ReadFrames(scratch)
		for i, plane := range scratch {
			samples[i] = append(samples[i], plane[:n]...)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode PCM instrument %q: %w", path, err)
		}
	}
	return NewPCMInstrument[T](PCMInstrumentConfig[float64]{
		Samples:       samples,
		Format:        format,
		RootHz:        options.RootHz,
		Envelope:      options.Envelope,
		PanEnvelope:   options.PanEnvelope,
		PitchEnvelope: options.PitchEnvelope,
		Loop:          options.Loop,
		SustainLoop:   options.SustainLoop,
	})
}
