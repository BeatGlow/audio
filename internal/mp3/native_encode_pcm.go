package mp3

import (
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

const (
	mpeg1EncodeSubbands      = 32
	mpeg1EncodeGranuleSlots  = 18
	mpeg1EncodeGranuleFrames = mpeg1EncodeSubbands * mpeg1EncodeGranuleSlots
	mpeg1EncodeFrameSamples  = 2 * mpeg1EncodeGranuleFrames
	mpeg1AnalysisPhases      = 64
)

// MPEG1PCMEncoder accepts normalized planar PCM and writes MPEG-1 Layer III
// CBR frames. The stream has no gapless metadata. Raw decoder output
// delays the input by 1057 samples per channel, including synthesis delay.
type MPEG1PCMEncoder struct {
	spectrum *MPEG1SpectrumEncoder
	output   io.Writer
	analysis [2]mpeg1PCMAnalysis
	pending  [2][mpeg1EncodeFrameSamples]float32
	count    int
	encoded  []byte
	started  bool
	ended    bool
	result   error
}

// NewMPEG1PCMEncoder configures mono or stereo at 44.1 or 48 kHz.
func NewMPEG1PCMEncoder(output io.Writer, rate, channels, bitrateKbps int) (*MPEG1PCMEncoder, error) {
	if output == nil {
		return nil, fmt.Errorf("%w: MP3 encoder needs an output", audio.ErrFormat)
	}
	spectrum, err := NewMPEG1SpectrumEncoder(rate, channels, bitrateKbps)
	if err != nil {
		return nil, err
	}
	return &MPEG1PCMEncoder{spectrum: spectrum, output: output}, nil
}

// WriteFrames copies planar PCM and writes each completed MP3 frame. Samples
// must be finite in [-1, 1]. A destination error ends the stream.
func (e *MPEG1PCMEncoder) WriteFrames(src audio.Buffer[float32]) (int, error) {
	if e.ended {
		if e.result != nil {
			return 0, e.result
		}
		return 0, io.ErrClosedPipe
	}
	channels := e.spectrum.channels
	frames := src.Frames()
	if !mpeg1ValidInput(src, frames, channels) {
		return 0, fmt.Errorf("%w: MP3 requires equal-sized planes of normalized finite PCM", audio.ErrFormat)
	}

	written := 0
	for written < frames {
		count := min(frames-written, mpeg1EncodeFrameSamples-e.count)
		for ch := range channels {
			copy(e.pending[ch][e.count:], src[ch][written:written+count])
		}
		e.count += count
		written += count
		e.started = true
		if e.count == mpeg1EncodeFrameSamples {
			if err := e.writeFrame(); err != nil {
				e.ended, e.result = true, err
				return written, err
			}
		}
	}
	return written, nil
}

func mpeg1ValidInput(src audio.Buffer[float32], frames, channels int) bool {
	if len(src) != channels {
		return false
	}
	for _, plane := range src {
		if len(plane) != frames {
			return false
		}
		for _, value := range plane {
			if !(value >= -1 && value <= 1) {
				return false
			}
		}
	}
	return true
}

// Finish pads the partial frame, if any, then drains one full frame of
// analysis history. An empty input writes no MPEG frames.
func (e *MPEG1PCMEncoder) Finish() error {
	if e.ended {
		return e.result
	}
	e.ended = true
	if !e.started {
		return nil
	}
	if e.count != 0 {
		for ch := range e.spectrum.channels {
			clear(e.pending[ch][e.count:])
		}
		if err := e.writeFrame(); err != nil {
			e.result = err
			return err
		}
	}
	clear(e.pending[:])
	e.result = e.writeFrame()
	return e.result
}

func (e *MPEG1PCMEncoder) writeFrame() error {
	var spectra [2][2]MPEG1LongSpectrum
	for granule := range spectra {
		start := granule * mpeg1EncodeGranuleFrames
		for ch := range e.spectrum.channels {
			e.analysis[ch].transform(
				e.pending[ch][start:start+mpeg1EncodeGranuleFrames],
				&spectra[granule][ch],
			)
		}
	}

	frame, err := e.spectrum.AppendFrame(e.encoded[:0], &spectra)
	if err != nil {
		return err
	}
	e.encoded = frame
	n, err := e.output.Write(frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return io.ErrShortWrite
	}
	e.count = 0
	return nil
}

type mpeg1PCMAnalysis struct {
	pcm      [len(mpeg1AnalysisWindow)]float64
	previous [mpeg1EncodeSubbands][mpeg1EncodeGranuleSlots]float64
}

func (a *mpeg1PCMAnalysis) transform(input []float32, spectrum *MPEG1LongSpectrum) {
	var subband [mpeg1EncodeSubbands][mpeg1EncodeGranuleSlots]float64
	for slot := range mpeg1EncodeGranuleSlots {
		a.filter(input[slot*mpeg1EncodeSubbands:], slot, &subband)
	}

	for band, current := range subband {
		previous := &a.previous[band]
		for line, row := range mpeg1LongMDCT {
			var sum float64
			for i := range previous {
				sum += previous[i]*row[i] + current[i]*row[i+len(previous)]
			}
			spectrum[band*mpeg1EncodeGranuleSlots+line] = float32(sum)
		}
		*previous = current
	}
	mpeg1EncodeAlias(spectrum)
}

// ISO/IEC 11172-3:1993 Annex C.1.3 and Figure C.4. Each new group of
// samples advances the analysis history by one subband sample.
func (a *mpeg1PCMAnalysis) filter(input []float32, slot int, subband *[mpeg1EncodeSubbands][mpeg1EncodeGranuleSlots]float64) {
	copy(a.pcm[mpeg1EncodeSubbands:], a.pcm[:])
	for i := range mpeg1EncodeSubbands {
		a.pcm[i] = float64(input[mpeg1EncodeSubbands-1-i])
	}

	var folded [mpeg1AnalysisPhases]float64
	for i, coefficient := range mpeg1AnalysisWindow {
		folded[i%mpeg1AnalysisPhases] += coefficient * a.pcm[i]
	}
	for band, row := range mpeg1AnalysisMatrix {
		var sum float64
		for i, value := range folded {
			sum += row[i] * value
		}
		// Compensate for the reversed frequency axis in odd subbands.
		if band&slot&1 != 0 {
			sum = -sum
		}
		subband[band][slot] = sum
	}
}

var mpeg1AnalysisMatrix = func() [mpeg1EncodeSubbands][mpeg1AnalysisPhases]float64 {
	var matrix [mpeg1EncodeSubbands][mpeg1AnalysisPhases]float64
	for band := range matrix {
		for phase := range matrix[band] {
			matrix[band][phase] = math.Cos(math.Pi * float64((2*band+1)*(phase-16)) / 64)
		}
	}
	return matrix
}()

// ISO/IEC 11172-3:1993 Annex C.1.5.3.3, normal block. Precompute the
// sine window and MDCT matrix. The decoder's IMDCT omits the scale factor.
var mpeg1LongMDCT = func() [mpeg1EncodeGranuleSlots][2 * mpeg1EncodeGranuleSlots]float64 {
	var matrix [mpeg1EncodeGranuleSlots][2 * mpeg1EncodeGranuleSlots]float64
	for k := range matrix {
		for i := range matrix[k] {
			window := math.Sin(math.Pi * (float64(i) + 0.5) / 36)
			angle := math.Pi * float64((2*i+19)*(2*k+1)) / 72
			matrix[k][i] = window * math.Cos(angle) / 9
		}
	}
	return matrix
}()

var mpeg1EncodeAliasCoefficients = func() [8][2]float32 {
	// ISO/IEC 11172-3:1993 Table B.9.
	c := [...]float64{-0.6, -0.535, -0.33, -0.185, -0.095, -0.041, -0.0142, -0.0037}
	var coefficients [len(c)][2]float32
	for i, value := range c {
		cs := 1 / math.Sqrt(1+value*value)
		coefficients[i] = [2]float32{float32(cs), float32(value * cs)}
	}
	return coefficients
}()

// Rotate each subband boundary using the inverse of the synthesis
// butterfly (ISO/IEC 11172-3:1993 Figure C.8).
func mpeg1EncodeAlias(spectrum *MPEG1LongSpectrum) {
	for base := mpeg1EncodeGranuleSlots; base < len(spectrum); base += mpeg1EncodeGranuleSlots {
		for i, coefficients := range mpeg1EncodeAliasCoefficients {
			lo, hi := base-1-i, base+i
			cs, ca := coefficients[0], coefficients[1]
			a, b := spectrum[lo], spectrum[hi]
			spectrum[lo] = a*cs + b*ca
			spectrum[hi] = b*cs - a*ca
		}
	}
}
