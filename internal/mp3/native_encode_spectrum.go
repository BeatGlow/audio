package mp3

import (
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
)

// MPEG1LongSpectrum is one channel's frequency lines for a normal long
// granule, in subband order, scaled for the Layer III requantization equation.
type MPEG1LongSpectrum [576]float32

// MPEG1SpectrumEncoder writes MPEG-1 Layer III CBR frames from hybrid filterbank
// output. It uses normal long blocks and a single global gain with codebook 1
// or 7 per granule/channel. It is an internal stage for a future PCM encoder.
type MPEG1SpectrumEncoder struct {
	header       [4]byte
	channels     int
	sampleRate   int
	frameBytes   int
	remainder    int
	paddingPhase int
}

// NewMPEG1SpectrumEncoder configures mono or stereo at 44.1 or 48 kHz.
func NewMPEG1SpectrumEncoder(rate, channels, bitrateKbps int) (*MPEG1SpectrumEncoder, error) {
	// ISO/IEC 11172-3:1993 section 2.4.2.3, Layer III bitrate indices.
	bitrates := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	index := slices.Index(bitrates[:], bitrateKbps)
	if rate != 44100 && rate != 48000 || channels < 1 || channels > 2 || index < 1 {
		return nil, fmt.Errorf("MP3 encoder sample rate %d, channels %d, bitrate %d kb/s: %w", rate, channels, bitrateKbps, audio.ErrFormat)
	}

	const slotsPerKilobit = 144_000
	frameSlots := slotsPerKilobit * bitrateKbps
	encoder := &MPEG1SpectrumEncoder{
		header:     [4]byte{0xff, 0xfb, byte(index) << 4, 0},
		channels:   channels,
		sampleRate: rate,
		frameBytes: frameSlots / rate,
		remainder:  frameSlots % rate,
	}
	if rate == 48000 {
		encoder.header[2] |= 1 << 2
	}
	if channels == 1 {
		encoder.header[3] |= 3 << 6
	}
	return encoder, nil
}

// AppendFrame appends one coded frame (1152 samples per channel). The first
// dimension of spectrum is granule, the second is channel. Only the configured
// channels are consumed. Invalid input leaves dst and the frame cadence intact.
func (e *MPEG1SpectrumEncoder) AppendFrame(dst []byte, spectrum *[2][2]MPEG1LongSpectrum) ([]byte, error) {
	if e.sampleRate == 0 || spectrum == nil {
		return dst, audio.ErrFormat
	}
	paddingPhase := e.paddingPhase + e.remainder
	frameBytes := e.frameBytes
	header := e.header
	if paddingPhase >= e.sampleRate {
		frameBytes++
		header[2] |= 1 << 1
		paddingPhase -= e.sampleRate
	}

	sideBytes, privateBits := 17, 5
	if e.channels == 2 {
		sideBytes, privateBits = 32, 3
	}
	mainOffset := len(header) + sideBytes
	budget := (frameBytes - mainOffset) * 8
	var granules [2][2]mpeg1EncodeGranule
	for gr := range granules {
		for ch := range e.channels {
			// Reserve an equal share of main data for each granule/channel.
			coded, err := mpeg1QuantizeSpectrum(&spectrum[gr][ch], budget/(2*e.channels))
			if err != nil {
				return dst, err
			}
			granules[gr][ch] = coded
		}
	}

	start := len(dst)
	dst = append(dst, make([]byte, frameBytes)...)
	frame := dst[start:]
	copy(frame, header[:])
	side := mpeg1EncodeBits{data: frame[len(header):mainOffset]}
	side.write(0, 9+privateBits+4*e.channels) // main_data_begin, private_bits, scfsi
	main := mpeg1EncodeBits{data: frame[mainOffset:]}
	for gr := range granules {
		for ch := range e.channels {
			coded := &granules[gr][ch]
			coded.writeSideInfo(&side)
			coded.writeMainData(&main)
		}
	}
	e.paddingPhase = paddingPhase
	return dst, nil
}

type mpeg1EncodeBits struct {
	data []byte
	pos  int
}

// write serializes unsigned fields MSB-first into a zero-filled buffer.
func (w *mpeg1EncodeBits) write(value, n int) {
	for i := n - 1; i >= 0; i-- {
		w.data[w.pos/8] |= byte((value>>i)&1) << (7 - w.pos%8)
		w.pos++
	}
}

type mpeg1EncodeGranule struct {
	values   [576]int8
	bits     int
	pairs    int
	gain     int
	codebook int
}

func (g *mpeg1EncodeGranule) writeSideInfo(w *mpeg1EncodeBits) {
	// ISO/IEC 11172-3:1993 section 2.4.1.7, normal long-block fields.
	w.write(g.bits, 12)
	w.write(g.pairs, 9)
	w.write(g.gain, 8)
	w.write(0, 4) // scalefac_compress: no scalefactors
	w.write(0, 1) // window_switching_flag: normal long block
	for range 3 {
		w.write(g.codebook, 5)
	}
	w.write(0, 4) // region0_count
	w.write(0, 3) // region1_count
	w.write(0, 3) // preflag, scalefac_scale, count1table_select
}

func (g *mpeg1EncodeGranule) writeMainData(w *mpeg1EncodeBits) {
	for i := 0; i < g.pairs*2; i += 2 {
		x, y := g.values[i], g.values[i+1]
		code := mpeg1EncodeCode(g.codebook, x, y)
		w.write(int(code.value), int(code.length))
		mpeg1WriteSign(w, x)
		mpeg1WriteSign(w, y)
	}
}

func mpeg1WriteSign(w *mpeg1EncodeBits, value int8) {
	switch {
	case value < 0:
		w.write(1, 1)
	case value > 0:
		w.write(0, 1)
	}
}

func mpeg1QuantizeSpectrum(spectrum *MPEG1LongSpectrum, budget int) (mpeg1EncodeGranule, error) {
	var best mpeg1EncodeGranule
	bestError := 0.0
	for _, value := range spectrum {
		x := float64(value)
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return best, fmt.Errorf("MP3 encoder needs a finite spectrum: %w", audio.ErrFormat)
		}
		bestError += x * x // Empty granule is always a legal candidate.
	}
	if bestError == 0 {
		return best, nil
	}

	budget = min(budget, 4095) // part2_3_length has 12 bits.
	for gain := range 256 {
		candidate, distortion := mpeg1QuantizeGain(spectrum, gain)
		if distortion >= bestError {
			continue
		}
		candidate.countBits()
		if candidate.bits <= budget {
			best, bestError = candidate, distortion
		}
	}
	return best, nil
}

func mpeg1QuantizeGain(spectrum *MPEG1LongSpectrum, gain int) (mpeg1EncodeGranule, float64) {
	// Requantization levels, ISO/IEC 11172-3:1993 §2.4.3.4.7.1, with
	// zero scalefactors and preflag. Midpoints give nearest-value decisions.
	var levels [6]float64
	var thresholds [5]float64
	step := math.Exp2(float64(gain-210) / 4)
	for i := 1; i < len(levels); i++ {
		levels[i] = step * mpeg1EncodePower43[i]
		thresholds[i-1] = (levels[i-1] + levels[i]) / 2
	}

	candidate := mpeg1EncodeGranule{gain: gain, codebook: 1}
	distortion := 0.0
	for i, value := range spectrum {
		magnitude := math.Abs(float64(value))
		var level int8
		for _, threshold := range thresholds {
			if magnitude <= threshold {
				break
			}
			level++
		}
		residual := magnitude - levels[level]
		distortion += residual * residual
		if level != 0 {
			candidate.pairs = i/2 + 1
		}
		if level > 1 {
			candidate.codebook = 7
		}
		if value < 0 {
			level = -level
		}
		candidate.values[i] = level
	}
	return candidate, distortion
}

func (g *mpeg1EncodeGranule) countBits() {
	for i := 0; i < g.pairs*2; i += 2 {
		x, y := g.values[i], g.values[i+1]
		g.bits += int(mpeg1EncodeCode(g.codebook, x, y).length)
		if x != 0 {
			g.bits++
		}
		if y != 0 {
			g.bits++
		}
	}
}

var mpeg1EncodePower43 = [6]float64{
	0, 1, math.Pow(2, 4.0/3), math.Pow(3, 4.0/3), math.Pow(4, 4.0/3), math.Pow(5, 4.0/3),
}

type mpeg1EncodeHuffmanCode struct {
	value  uint8
	length uint8
}

func mpeg1EncodeCode(codebook int, x, y int8) mpeg1EncodeHuffmanCode {
	if x < 0 {
		x = -x
	}
	if y < 0 {
		y = -y
	}
	if codebook == 1 {
		return mpeg1EncodeTable1[x][y]
	}
	return mpeg1EncodeTable7[x][y]
}

// ISO/IEC 11172-3:1993 table B.7. Lengths do not include sign bits.
var mpeg1EncodeTable1 = [2][2]mpeg1EncodeHuffmanCode{
	{{1, 1}, {1, 3}},
	{{1, 2}, {0, 3}},
}

var mpeg1EncodeTable7 = [6][6]mpeg1EncodeHuffmanCode{
	{{1, 1}, {2, 3}, {10, 6}, {19, 8}, {16, 8}, {10, 9}},
	{{3, 3}, {3, 4}, {7, 6}, {10, 7}, {5, 7}, {3, 8}},
	{{11, 6}, {4, 5}, {13, 7}, {17, 8}, {8, 8}, {4, 9}},
	{{12, 7}, {11, 7}, {18, 8}, {15, 9}, {11, 9}, {2, 9}},
	{{7, 7}, {6, 8}, {9, 8}, {14, 9}, {3, 9}, {1, 10}},
	{{6, 8}, {4, 8}, {5, 9}, {3, 10}, {2, 10}, {0, 10}},
}
