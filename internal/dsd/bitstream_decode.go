package dsd

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp"
)

const dsdMaxPCMRate = 768000

type dsdDecimator interface {
	Process(dst, src [][]float64) (written, consumed int, err error)
	SeekFrame(frame int64, seekInput func(int64) error) error
}

func newDSDDecimator(inputRate, outputRate, passband, channels int) (dsdDecimator, error) {
	if channels == 2 {
		// The stereo DSP filter uses the available SIMD convolution.
		filter, err := dsp.NewDecimator(dsp.DecimationProfile{
			InputHz: inputRate, OutputHz: outputRate, PassbandHz: passband,
		})
		if err == nil {
			return &stereoDSDDecimator{
				Decimator: filter,
				input:     make([]dsp.Stereo, DSFBlockBytes),
				output:    make([]dsp.Stereo, DSFBlockBytes/4+1),
			}, nil
		}
	}
	return dsp.NewPlanarResampler(inputRate, outputRate, passband, channels)
}

type stereoDSDDecimator struct {
	*dsp.Decimator
	input, output []dsp.Stereo
}

func (d *stereoDSDDecimator) Process(dst, src [][]float64) (int, int, error) {
	input := d.input[:len(src[0])]
	for i := range input {
		input[i] = dsp.Stereo{float32(src[0][i]), float32(src[1][i])}
	}
	written := d.Decimator.Process(d.output, input)
	for i, frame := range d.output[:written] {
		dst[0][i], dst[1][i] = float64(frame[0]), float64(frame[1])
	}
	return written, len(input), nil
}

func newDSDPlanes(channels, frames int) audio.Buffer[float64] {
	buffer := make(audio.Buffer[float64], channels)
	data := make([]float64, channels*frames)
	for ch := range buffer {
		buffer[ch] = data[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	return buffer
}
