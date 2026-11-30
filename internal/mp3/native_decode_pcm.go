package mp3

import (
	"fmt"
	"io"
	"math"
)

const mpeg1GranuleSamples = 576

// LayerIIIPCMDecoder decodes consecutive MPEG Layer III frames. Its zero value
// begins without bit reservoir or filter history.
type LayerIIIPCMDecoder struct {
	parser     LayerIIIFrameParser
	filter     [2]mpeg1SynthesisFilter
	sampleRate int
	channels   int
}

// DecodeFrame consumes one frame from the beginning of input. It writes
// untrimmed, interleaved samples to dst and returns the frame metadata.
// Decode errors leave the output and decoder unchanged.
func (d *LayerIIIPCMDecoder) DecodeFrame(input []byte, dst []float32) (LayerIIIFrame, error) {
	return d.DecodeFrameSized(input, dst, 0)
}

// DecodeFrameSized takes the inferred unpadded length of a free-format frame,
// or zero for a frame with a bitrate listed in its header.
func (d *LayerIIIPCMDecoder) DecodeFrameSized(input []byte, dst []float32, unpaddedBytes int) (LayerIIIFrame, error) {
	parser := d.parser
	frame, err := parser.ParseSized(input, unpaddedBytes)
	if err != nil {
		return LayerIIIFrame{}, err
	}
	if len(dst) < frame.Channels*frame.Samples {
		return LayerIIIFrame{}, io.ErrShortBuffer
	}
	if d.sampleRate != 0 && (d.sampleRate != frame.SampleRate || d.channels != frame.Channels) {
		return LayerIIIFrame{}, fmt.Errorf("%w: MPEG Layer III PCM format changed", ErrCorruptStream)
	}

	bands := layerIIIBands[frame.SampleRate]
	mpeg1 := frame.Version == layerIIIMPEG1
	granuleCount := frame.Samples / mpeg1GranuleSamples
	var spectra [2][2][mpeg1GranuleSamples]float64
	var scale [2]layerIIIScaleFactors
	bits := mpeg1AudioBits{data: frame.MainData}
	for gr := range granuleCount {
		for ch := range frame.Channels {
			info := &frame.Granules[gr][ch]
			bits.end = bits.pos + info.Part23Length
			if mpeg1 {
				reuse := uint8(0)
				if gr != 0 {
					reuse = frame.SCFSI[ch]
				}
				err = decodeMPEG1Scales(&bits, *info, reuse, &scale[ch])
			} else {
				intensity := ch == 1 && frame.ChannelMode == 1 && frame.ModeExtension&1 != 0
				err = decodeLSFScales(&bits, info, intensity, &scale[ch])
			}
			if err != nil {
				return LayerIIIFrame{}, err
			}
			var values [mpeg1GranuleSamples]int
			if err := decodeLayerIIIHuffman(&bits, *info, bands, &values); err != nil {
				return LayerIIIFrame{}, err
			}
			requantizeLayerIII(&spectra[gr][ch], &values, &scale[ch], *info, bands)
			bits.pos = bits.end
		}
		if frame.ChannelMode == 1 {
			stereoLayerIII(&spectra[gr], frame.ModeExtension, frame.Granules[gr][1], &scale[1], bands, mpeg1)
		}
	}

	for gr := range granuleCount {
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
func (d *LayerIIIPCMDecoder) Reset() { *d = LayerIIIPCMDecoder{} }

type layerIIIBandLimits struct {
	long      [23]int
	short     [14]int
	mixedLong int
}

// ISO/IEC 11172-3 Table B.8 and ISO/IEC 13818-3 Table B.2 define the
// standardized band boundaries. MPEG-2.5 reuses the 16 kHz boundaries
// at 11.025 and 12 kHz and defines a separate 8 kHz layout.
var layerIIIBands = map[int]*layerIIIBandLimits{
	32000: {
		long:      [23]int{0, 4, 8, 12, 16, 20, 24, 30, 36, 44, 54, 66, 82, 102, 126, 156, 194, 240, 296, 364, 448, 550, 576},
		short:     [14]int{0, 4, 8, 12, 16, 22, 30, 42, 58, 78, 104, 138, 180, 192},
		mixedLong: 8,
	},
	44100: {
		long:      [23]int{0, 4, 8, 12, 16, 20, 24, 30, 36, 44, 52, 62, 74, 90, 110, 134, 162, 196, 238, 288, 342, 418, 576},
		short:     [14]int{0, 4, 8, 12, 16, 22, 30, 40, 52, 66, 84, 106, 136, 192},
		mixedLong: 8,
	},
	48000: {
		long:      [23]int{0, 4, 8, 12, 16, 20, 24, 30, 36, 42, 50, 60, 72, 88, 106, 128, 156, 190, 230, 276, 330, 384, 576},
		short:     [14]int{0, 4, 8, 12, 16, 22, 28, 38, 50, 64, 80, 100, 126, 192},
		mixedLong: 8,
	},
	16000: &bandsLSF16,
	22050: {
		long:      [23]int{0, 6, 12, 18, 24, 30, 36, 44, 54, 66, 80, 96, 116, 140, 168, 200, 238, 284, 336, 396, 464, 522, 576},
		short:     [14]int{0, 4, 8, 12, 18, 24, 32, 42, 56, 74, 100, 132, 174, 192},
		mixedLong: 6,
	},
	24000: {
		long:      [23]int{0, 6, 12, 18, 24, 30, 36, 44, 54, 66, 80, 96, 114, 136, 162, 194, 232, 278, 332, 394, 464, 540, 576},
		short:     [14]int{0, 4, 8, 12, 18, 26, 36, 48, 62, 80, 104, 136, 180, 192},
		mixedLong: 6,
	},
	11025: &bandsLSF16,
	12000: &bandsLSF16,
	8000: {
		long:      [23]int{0, 12, 24, 36, 48, 60, 72, 88, 108, 132, 160, 192, 232, 280, 336, 400, 476, 566, 568, 570, 572, 574, 576},
		short:     [14]int{0, 8, 16, 24, 36, 52, 72, 96, 124, 160, 162, 164, 166, 192},
		mixedLong: 6,
	},
}

var bandsLSF16 = layerIIIBandLimits{
	long:      [23]int{0, 6, 12, 18, 24, 30, 36, 44, 54, 66, 80, 96, 116, 140, 168, 200, 238, 284, 336, 396, 464, 522, 576},
	short:     [14]int{0, 4, 8, 12, 18, 26, 36, 48, 62, 80, 104, 134, 174, 192},
	mixedLong: 6,
}

type layerIIIScaleFactors struct {
	long           [22]int
	short          [13][3]int
	longIntensity  [22]int
	shortIntensity [13][3]int
}

var mpeg1ScaleWidths = [16][2]int{
	{0, 0}, {0, 1}, {0, 2}, {0, 3}, {3, 0}, {1, 1}, {1, 2}, {1, 3},
	{2, 1}, {2, 2}, {2, 3}, {3, 1}, {3, 2}, {3, 3}, {4, 2}, {4, 3},
}

func decodeMPEG1Scales(b *mpeg1AudioBits, g LayerIIIGranule, reuse uint8, s *layerIIIScaleFactors) error {
	width := mpeg1ScaleWidths[g.ScalefacCompress]
	if g.BlockType == 2 {
		*s = layerIIIScaleFactors{}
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

func requantizeLayerIII(
	dst *[mpeg1GranuleSamples]float64, src *[mpeg1GranuleSamples]int,
	s *layerIIIScaleFactors, g LayerIIIGranule, bands *layerIIIBandLimits,
) {
	longBands, shortStart := bands.blockLayout(g)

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

func (b *layerIIIBandLimits) blockLayout(g LayerIIIGranule) (longBands, shortStart int) {
	switch {
	case g.BlockType != 2:
		return 22, 13
	case g.MixedBlock:
		return b.mixedLong, 3
	default:
		return 0, 0
	}
}

func stereoLayerIII(
	s *[2][mpeg1GranuleSamples]float64, mode uint8, g LayerIIIGranule,
	scales *layerIIIScaleFactors, bands *layerIIIBandLimits, mpeg1 bool,
) {
	midSide := mode&2 != 0
	intensity := mode&1 != 0
	if !intensity {
		if midSide {
			for i := range s[0] {
				layerIIIStereoLine(s, i, true, -1, mpeg1, 0)
			}
		}
		return
	}

	longBands, shortStart := bands.blockLayout(g)
	longPositions, shortPositions := &scales.longIntensity, &scales.shortIntensity
	if mpeg1 {
		longPositions, shortPositions = &scales.long, &scales.short
	}
	intensityScale := g.ScalefacCompress & 1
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
		pos := -1
		if band > longOccupied {
			pos = longPositions[min(band, 20)]
			// If the preceding band has right-channel data, the final
			// LSF band defaults to intensity position zero.
			if !mpeg1 && band == 21 && longOccupied == 20 {
				pos = 0
			}
		}
		for i := bands.long[band]; i < bands.long[band+1]; i++ {
			layerIIIStereoLine(s, i, midSide, pos, mpeg1, intensityScale)
		}
	}
	for band := shortStart; band < 13; band++ {
		for window := range 3 {
			pos := -1
			if band > shortOccupied[window] {
				pos = shortPositions[min(band, 11)][window]
				if !mpeg1 && band == 12 && shortOccupied[window] == 11 {
					pos = 0
				}
			}
			for i := bands.short[band]; i < bands.short[band+1]; i++ {
				layerIIIStereoLine(s, 3*i+window, midSide, pos, mpeg1, intensityScale)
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

func layerIIIStereoLine(s *[2][mpeg1GranuleSamples]float64, i int, midSide bool, position int, mpeg1 bool, intensityScale uint16) {
	left, right := s[0][i], s[1][i]
	switch {
	case mpeg1 && position >= 0 && position < len(mpeg1IntensityGain):
		gain := mpeg1IntensityGain[position]
		s[0][i], s[1][i] = left*gain, left*(1-gain)
	case !mpeg1 && position >= 0:
		// ISO/IEC 13818-3 section 2.4.3.2.
		gain := math.Exp2(-float64((position+1)/2*int(intensityScale+1)) / 4)
		if position%2 != 0 {
			s[0][i], s[1][i] = left*gain, left
		} else {
			s[0][i], s[1][i] = left, left*gain
		}
	case midSide:
		s[0][i], s[1][i] = (left+right)*math.Sqrt2/2, (left-right)*math.Sqrt2/2
	}
}
