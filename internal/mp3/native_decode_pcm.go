package mp3

import (
	"fmt"
	"io"
	"math"
)

const (
	mpeg1GranuleSamples = 576
	mpeg1FrameSamples   = 2 * mpeg1GranuleSamples
)

// MPEG1PCMDecoder decodes consecutive MPEG-1 Layer III frames with listed
// bitrates. Its zero value begins without bit reservoir or filter history.
type MPEG1PCMDecoder struct {
	parser     MPEG1FrameParser
	filter     [2]mpeg1SynthesisFilter
	sampleRate int
	channels   int
}

// DecodeFrame consumes one frame from the beginning of input. It writes
// 1152 untrimmed, interleaved samples per channel to dst and returns the frame
// metadata on success. Decode errors leave the output and decoder unchanged.
func (d *MPEG1PCMDecoder) DecodeFrame(input []byte, dst []float32) (MPEG1Frame, error) {
	parser := d.parser
	frame, err := parser.Parse(input)
	if err != nil {
		return MPEG1Frame{}, err
	}
	if len(dst) < frame.Channels*mpeg1FrameSamples {
		return MPEG1Frame{}, io.ErrShortBuffer
	}
	if d.sampleRate != 0 && (d.sampleRate != frame.SampleRate || d.channels != frame.Channels) {
		return MPEG1Frame{}, fmt.Errorf("%w: MPEG-1 PCM format changed", ErrCorruptStream)
	}

	bands := mpeg1Bands[frame.SampleRate]
	var spectra [2][2][mpeg1GranuleSamples]float64
	var scale [2]mpeg1ScaleFactors
	bits := mpeg1AudioBits{data: frame.MainData}
	for gr := range spectra {
		for ch := range frame.Channels {
			info := frame.Granules[gr][ch]
			bits.end = bits.pos + info.Part23Length
			reuse := uint8(0)
			if gr != 0 {
				reuse = frame.SCFSI[ch]
			}
			if err := decodeMPEG1Scales(&bits, info, reuse, &scale[ch]); err != nil {
				return MPEG1Frame{}, err
			}
			var values [mpeg1GranuleSamples]int
			if err := decodeMPEG1Huffman(&bits, info, &bands.long, &values); err != nil {
				return MPEG1Frame{}, err
			}
			requantizeMPEG1(&spectra[gr][ch], &values, &scale[ch], info, bands)
			bits.pos = bits.end
		}
		if frame.ChannelMode == 1 {
			stereoMPEG1(&spectra[gr], frame.ModeExtension, frame.Granules[gr][1], &scale[1], bands)
		}
	}

	for gr := range spectra {
		for ch := range frame.Channels {
			d.filter[ch].synthesize(&spectra[gr][ch], frame.Granules[gr][ch],
				dst[gr*mpeg1GranuleSamples*frame.Channels+ch:], frame.Channels)
		}
	}
	d.parser = parser
	d.sampleRate, d.channels = frame.SampleRate, frame.Channels
	return frame, nil
}

// Reset clears the reservoir, transform overlap, and synthesis history.
func (d *MPEG1PCMDecoder) Reset() { *d = MPEG1PCMDecoder{} }

type mpeg1BandLimits struct {
	long  [23]int
	short [14]int
}

// ISO/IEC 11172-3 Table B.8 gives band starts through the last transmitted
// factor, followed here by the unscaled final band and the spectral length.
var mpeg1Bands = map[int]*mpeg1BandLimits{
	32000: {
		long:  [23]int{0, 4, 8, 12, 16, 20, 24, 30, 36, 44, 54, 66, 82, 102, 126, 156, 194, 240, 296, 364, 448, 550, 576},
		short: [14]int{0, 4, 8, 12, 16, 22, 30, 42, 58, 78, 104, 138, 180, 192},
	},
	44100: {
		long:  [23]int{0, 4, 8, 12, 16, 20, 24, 30, 36, 44, 52, 62, 74, 90, 110, 134, 162, 196, 238, 288, 342, 418, 576},
		short: [14]int{0, 4, 8, 12, 16, 22, 30, 40, 52, 66, 84, 106, 136, 192},
	},
	48000: {
		long:  [23]int{0, 4, 8, 12, 16, 20, 24, 30, 36, 42, 50, 60, 72, 88, 106, 128, 156, 190, 230, 276, 330, 384, 576},
		short: [14]int{0, 4, 8, 12, 16, 22, 28, 38, 50, 64, 80, 100, 126, 192},
	},
}

type mpeg1ScaleFactors struct {
	long  [22]int
	short [13][3]int
}

var mpeg1ScaleWidths = [16][2]int{
	{0, 0}, {0, 1}, {0, 2}, {0, 3}, {3, 0}, {1, 1}, {1, 2}, {1, 3},
	{2, 1}, {2, 2}, {2, 3}, {3, 1}, {3, 2}, {3, 3}, {4, 2}, {4, 3},
}

func decodeMPEG1Scales(b *mpeg1AudioBits, g MPEG1Granule, reuse uint8, s *mpeg1ScaleFactors) error {
	width := mpeg1ScaleWidths[g.ScalefacCompress]
	if g.BlockType == 2 {
		*s = mpeg1ScaleFactors{}
		first := 0
		if g.MixedBlock {
			first = 3
			for band := range 8 {
				value, ok := b.read(width[0])
				if !ok {
					return fmt.Errorf("%w: incomplete mixed-block scalefactors", ErrCorruptStream)
				}
				s.long[band] = value
			}
		}
		for band := first; band < 12; band++ {
			n := width[0]
			if band >= 6 {
				n = width[1]
			}
			for window := range 3 {
				value, ok := b.read(n)
				if !ok {
					return fmt.Errorf("%w: incomplete short-block scalefactors", ErrCorruptStream)
				}
				s.short[band][window] = value
			}
		}
		return nil
	}
	boundaries := [...]int{0, 6, 11, 16, 21}
	for group := range 4 {
		if reuse&(8>>group) != 0 {
			continue
		}
		for band := boundaries[group]; band < boundaries[group+1]; band++ {
			value, ok := b.read(width[group/2])
			if !ok {
				return fmt.Errorf("%w: incomplete long-block scalefactors", ErrCorruptStream)
			}
			s.long[band] = value
		}
	}
	return nil
}

var mpeg1Preemphasis = [22]int{
	11: 1, 1, 1, 1, 2, 2, 3, 3, 3, 2,
}

var mpeg1Power43 = func() [8207]float64 {
	var table [8207]float64 // Largest magnitude: 15 + (1<<13) - 1.
	for i := range table {
		table[i] = math.Pow(float64(i), 4.0/3)
	}
	return table
}()

func mpeg1ScaleMagnitude(value int, gain float64) float64 {
	if value < 0 {
		return -mpeg1Power43[-value] * gain
	}
	return mpeg1Power43[value] * gain
}

func requantizeMPEG1(
	dst *[mpeg1GranuleSamples]float64, src *[mpeg1GranuleSamples]int,
	s *mpeg1ScaleFactors, g MPEG1Granule, bands *mpeg1BandLimits,
) {
	longBands := 22
	shortStart := 13
	if g.BlockType == 2 {
		longBands = 0
		shortStart = 0
		if g.MixedBlock {
			longBands, shortStart = 8, 3
		}
	}

	multiplier := 0.5
	if g.ScalefacScale {
		multiplier = 1
	}
	baseGain := float64(int(g.GlobalGain)-210) / 4
	for band := range longBands {
		scale := s.long[band]
		if g.Preflag {
			scale += mpeg1Preemphasis[band]
		}
		gain := math.Exp2(baseGain - multiplier*float64(scale))
		start, end := bands.long[band], bands.long[band+1]
		for i := start; i < end; i++ {
			dst[i] = mpeg1ScaleMagnitude(src[i], gain)
		}
	}
	for band := shortStart; band < len(s.short); band++ {
		start, end := bands.short[band], bands.short[band+1]
		for window := range 3 {
			gain := math.Exp2(baseGain - float64(2*g.SubblockGain[window]) - multiplier*float64(s.short[band][window]))
			offset := 3*start + window*(end-start)
			for i := start; i < end; i++ {
				dst[3*i+window] = mpeg1ScaleMagnitude(src[offset+i-start], gain)
			}
		}
	}
}

func stereoMPEG1(
	s *[2][mpeg1GranuleSamples]float64, mode uint8, g MPEG1Granule,
	scales *mpeg1ScaleFactors, bands *mpeg1BandLimits,
) {
	midSide := mode&2 != 0
	intensity := mode&1 != 0
	if !intensity {
		if midSide {
			for i := range s[0] {
				mpeg1StereoLine(s, i, true, 7)
			}
		}
		return
	}

	longBands, shortStart := 22, 13
	if g.BlockType == 2 {
		longBands, shortStart = 0, 0
		if g.MixedBlock {
			longBands, shortStart = 8, 3
		}
	}
	var shortOccupied [3]int
	for window := range 3 {
		shortOccupied[window] = -1
		for band := shortStart; band < 13; band++ {
			for i := bands.short[band]; i < bands.short[band+1]; i++ {
				if s[1][3*i+window] != 0 {
					shortOccupied[window] = band
					break
				}
			}
		}
	}

	longOccupied := -1
	for band := range longBands {
		for i := bands.long[band]; i < bands.long[band+1]; i++ {
			if s[1][i] != 0 {
				longOccupied = band
				break
			}
		}
	}
	if max(shortOccupied[0], shortOccupied[1], shortOccupied[2]) >= 0 {
		longOccupied = longBands - 1
	}
	for band := range longBands {
		pos := 7
		if band > longOccupied {
			pos = scales.long[min(band, 20)]
		}
		for i := bands.long[band]; i < bands.long[band+1]; i++ {
			mpeg1StereoLine(s, i, midSide, pos)
		}
	}
	for band := shortStart; band < 13; band++ {
		for window := range 3 {
			pos := 7
			if band > shortOccupied[window] {
				pos = scales.short[min(band, 11)][window]
			}
			for i := bands.short[band]; i < bands.short[band+1]; i++ {
				mpeg1StereoLine(s, 3*i+window, midSide, pos)
			}
		}
	}
}

var mpeg1IntensityGain = func() [7]float64 {
	var gain [7]float64
	for i := range gain {
		ratio := math.Tan(float64(i) * math.Pi / 12)
		gain[i] = ratio / (1 + ratio)
	}
	gain[6] = 1
	return gain
}()

func mpeg1StereoLine(s *[2][mpeg1GranuleSamples]float64, i int, midSide bool, intensityPosition int) {
	left, right := s[0][i], s[1][i]
	if intensityPosition < len(mpeg1IntensityGain) {
		gain := mpeg1IntensityGain[intensityPosition]
		s[0][i], s[1][i] = left*gain, left*(1-gain)
	} else if midSide {
		s[0][i], s[1][i] = (left+right)*math.Sqrt2/2, (left-right)*math.Sqrt2/2
	}
}
