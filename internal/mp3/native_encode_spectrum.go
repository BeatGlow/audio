package mp3

import (
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
)

// MPEG1LongSpectrum is one channel's frequency lines for a normal long
// granule, in subband order, scaled for the Layer III requantization equation.
type MPEG1LongSpectrum [576]float32

// MPEG1SpectrumEncoder writes MPEG-1 Layer III CBR frames from hybrid filterbank
// output. It uses normal long blocks and a single global gain per
// granule/channel, with separately selected Huffman books for the regions.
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
	bands := layerIIIBands[e.sampleRate]
	var granules [2][2]mpeg1EncodeGranule
	for gr := range granules {
		for ch := range e.channels {
			// Reserve an equal share of main data for each granule/channel.
			coded, err := mpeg1QuantizeSpectrum(&spectrum[gr][ch], budget/(2*e.channels), bands)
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
			coded.writeMainData(&main, bands)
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
