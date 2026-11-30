package mp3

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	layerIIIDecodeHeaderBytes = 4
	layerIIIReservoirBytes    = 511 // The largest 9-bit main_data_begin value.
	layerIIIMPEG1             = 3
)

var (
	// ErrLayerIIIFrameProfile identifies a frame outside the native parser's
	// Layer III profile or a free-format frame without an inferred size.
	ErrLayerIIIFrameProfile = errors.New("unsupported MPEG Layer III frame profile")

	// ErrLayerIIIReservoir identifies a frame that refers to unavailable history.
	ErrLayerIIIReservoir = errors.New("MPEG Layer III main data precedes available history")
)

// LayerIIIFrame is the side information and compressed main data needed to
// decode one MPEG Layer III frame. Its granules are indexed by time, then
// channel. MainData starts at the first granule's first scalefactor bit.
type LayerIIIFrame struct {
	Bytes         int
	Samples       int // Per channel.
	SampleRate    int
	Bitrate       int   // Bits per second.
	Version       uint8 // Header version ID: 3 for MPEG-1, 2 for MPEG-2, 0 for MPEG-2.5.
	Channels      int
	ChannelMode   uint8
	ModeExtension uint8
	SCFSI         [2]uint8 // Four reuse flags per channel, in bitstream order.
	Granules      [2][2]LayerIIIGranule
	MainData      []byte
	MainDataBits  int // Valid bits in MainData, excluding byte alignment padding.
}

// LayerIIIGranule describes one 576-sample interval in one channel.
type LayerIIIGranule struct {
	Part23Length     int
	BigValues        int // Count of Huffman-coded spectral pairs.
	GlobalGain       uint8
	ScalefacCompress uint16
	BlockType        uint8 // Zero denotes a normal long window.
	MixedBlock       bool
	TableSelect      [3]uint8
	SubblockGain     [3]uint8
	Region0Count     uint8 // Transmitted field for normal long windows.
	Region1Count     uint8 // Transmitted field for normal long windows.
	Preflag          bool
	ScalefacScale    bool
	Count1Table      uint8
}

// LayerIIIFrameParser assembles main data from consecutive Layer III
// frames. Its zero value starts with empty history.
type LayerIIIFrameParser struct {
	history [layerIIIReservoirBytes]byte
	length  int
}

// Parse reads a frame at the start of input and ignores bytes beyond it.
// The caller advances by the returned frame's Bytes. A frame with a missing
// reservoir is returned alongside ErrLayerIIIReservoir. Its payload becomes
// available to subsequent frames so parsing can resume after a midstream start.
// Other errors leave history unchanged.
func (p *LayerIIIFrameParser) Parse(input []byte) (LayerIIIFrame, error) {
	return p.ParseSized(input, 0)
}

// ParseSized takes the inferred unpadded frame length for a free-format
// stream. A zero length requires the frame header to specify a bitrate.
func (p *LayerIIIFrameParser) ParseSized(input []byte, unpaddedBytes int) (LayerIIIFrame, error) {
	frame, sideStart, err := layerIIIDecodeHeader(input, unpaddedBytes)
	if err != nil {
		return LayerIIIFrame{}, err
	}
	if len(input) < frame.Bytes {
		return LayerIIIFrame{}, io.ErrUnexpectedEOF
	}
	sideEnd := sideStart + frame.sideInfoBytes()
	if sideEnd > frame.Bytes {
		return LayerIIIFrame{}, fmt.Errorf("%w: frame too short for side information", ErrCorruptStream)
	}
	side := input[sideStart:sideEnd]
	if sideStart != layerIIIDecodeHeaderBytes &&
		layerIIIDecodeCRC(input[2:4], side) != binary.BigEndian.Uint16(input[4:6]) {
		return LayerIIIFrame{}, fmt.Errorf("%w: MPEG audio CRC mismatch", ErrCorruptStream)
	}
	back, err := frame.decodeSideInfo(side)
	if err != nil {
		return LayerIIIFrame{}, err
	}

	slots := input[sideEnd:frame.Bytes]
	dataBytes := (frame.MainDataBits + 7) / 8
	if dataBytes > back+len(slots) {
		return LayerIIIFrame{}, fmt.Errorf("%w: main data extends beyond the frame", ErrCorruptStream)
	}
	if back > p.length {
		p.saveSlots(slots)
		return frame, ErrLayerIIIReservoir
	}

	frame.MainData = make([]byte, dataBytes)
	n := copy(frame.MainData, p.history[p.length-back:p.length])
	copy(frame.MainData[n:], slots)
	p.saveSlots(slots)
	return frame, nil
}

func (f LayerIIIFrame) sideInfoBytes() int {
	if f.Version == layerIIIMPEG1 {
		if f.Channels == 1 {
			return 17
		}
		return 32
	}
	if f.Channels == 1 {
		return 9
	}
	return 17
}

// Reset discards history after a seek or other discontinuity.
func (p *LayerIIIFrameParser) Reset() {
	p.length = 0
}

// Only bytes from the main-data slots participate in the back-pointer.
func (p *LayerIIIFrameParser) saveSlots(slots []byte) {
	slots = slots[len(slots)-min(len(slots), len(p.history)):]
	keep := min(p.length, len(p.history)-len(slots))
	copy(p.history[:keep], p.history[p.length-keep:p.length])
	copy(p.history[keep:], slots)
	p.length = keep + len(slots)
}

// Header layout, rates, and frame length follow ISO/IEC 11172-3 and
// ISO/IEC 13818-3 sections 2.4.1.3 and 2.4.2.3. MPEG-2.5 uses the MPEG-2
// syntax at half its sample rate.
func layerIIIDecodeHeader(input []byte, unpaddedBytes int) (LayerIIIFrame, int, error) {
	if len(input) < layerIIIDecodeHeaderBytes {
		return LayerIIIFrame{}, 0, io.ErrUnexpectedEOF
	}
	if input[0] != 0xff || input[1]&0xe0 != 0xe0 {
		return LayerIIIFrame{}, 0, fmt.Errorf("%w: invalid frame sync", ErrCorruptStream)
	}
	version := (input[1] >> 3) & 3
	layer := (input[1] >> 1) & 3
	if version == 1 || layer == 0 {
		return LayerIIIFrame{}, 0, fmt.Errorf("%w: reserved version or layer", ErrCorruptStream)
	}
	if layer != 1 {
		return LayerIIIFrame{}, 0, ErrLayerIIIFrameProfile
	}
	bitrateIndex := input[2] >> 4
	rateIndex := (input[2] >> 2) & 3
	if bitrateIndex == 15 || rateIndex == 3 {
		return LayerIIIFrame{}, 0, fmt.Errorf("%w: reserved bitrate or sample rate", ErrCorruptStream)
	}
	if bitrateIndex == 0 && unpaddedBytes <= 0 {
		return LayerIIIFrame{}, 0, ErrLayerIIIFrameProfile
	}

	rates := [...]int{44_100, 48_000, 32_000}
	bitrates := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	rate := rates[rateIndex]
	samples := 1152
	if version != layerIIIMPEG1 {
		bitrates = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
		samples = 576
		rate /= 2
		if version == 0 {
			rate /= 2
		}
	}
	bitrate := bitrates[bitrateIndex] * 1_000
	frameBytes := samples / 8 * bitrate / rate
	if bitrateIndex == 0 {
		if unpaddedBytes > maxFreeFrameBytes {
			return LayerIIIFrame{}, 0, ErrLayerIIIFrameProfile
		}
		frameBytes = unpaddedBytes
		bitrate = frameBytes * rate / (samples / 8)
	}
	mode := input[3] >> 6
	frame := LayerIIIFrame{
		Bytes:         frameBytes + int((input[2]>>1)&1),
		Samples:       samples,
		SampleRate:    rate,
		Bitrate:       bitrate,
		Version:       version,
		Channels:      2,
		ChannelMode:   mode,
		ModeExtension: (input[3] >> 4) & 3,
	}
	if mode == 3 {
		frame.Channels = 1
	}
	sideStart := layerIIIDecodeHeaderBytes
	if input[1]&1 == 0 {
		sideStart += 2
	}
	return frame, sideStart, nil
}

// ISO/IEC 11172-3 section 2.4.3.1 and Table B.5 specify an MSB-first CRC
// covering the final two header bytes and the entire side information.
func layerIIIDecodeCRC(header, side []byte) uint16 {
	const polynomial = 0x8005
	c := uint16(0xffff)
	for _, field := range [2][]byte{header, side} {
		for _, value := range field {
			c ^= uint16(value) << 8
			for range 8 {
				if c&0x8000 != 0 {
					c = c<<1 ^ polynomial
				} else {
					c <<= 1
				}
			}
		}
	}
	return c
}

// Side-information layout follows ISO/IEC 11172-3 and 13818-3 section 2.4.1.7.
func (f *LayerIIIFrame) decodeSideInfo(side []byte) (int, error) {
	bits := layerIIISideBits{data: side}
	mpeg1 := f.Version == layerIIIMPEG1
	var back int
	if mpeg1 {
		back = int(bits.take(9))
		privateBits := 3
		if f.Channels == 1 {
			privateBits = 5
		}
		bits.take(privateBits)
		for ch := range f.Channels {
			f.SCFSI[ch] = uint8(bits.take(4))
		}
	} else {
		back = int(bits.take(8))
		bits.take(f.Channels)
	}
	for gr := range f.Samples / mpeg1GranuleSamples {
		for ch := range f.Channels {
			granule, err := bits.granule(mpeg1)
			if err != nil {
				return 0, err
			}
			f.Granules[gr][ch] = granule
			f.MainDataBits += granule.Part23Length
		}
	}
	return back, nil
}

// The caller supplies the complete side-information bytes. The fixed-width
// syntax consumes exactly that slice for either window-switching branch.
type layerIIISideBits struct {
	data []byte
	pos  int
}

func (b *layerIIISideBits) take(width int) uint16 {
	var value uint16
	for range width {
		bit := (b.data[b.pos/8] >> (7 - b.pos%8)) & 1
		value = value<<1 | uint16(bit)
		b.pos++
	}
	return value
}

func (b *layerIIISideBits) granule(mpeg1 bool) (LayerIIIGranule, error) {
	g := LayerIIIGranule{
		Part23Length: int(b.take(12)),
		BigValues:    int(b.take(9)),
		GlobalGain:   uint8(b.take(8)),
	}
	if mpeg1 {
		g.ScalefacCompress = b.take(4)
	} else {
		g.ScalefacCompress = b.take(9)
	}
	if g.BigValues > 288 {
		return LayerIIIGranule{}, fmt.Errorf("%w: more than 576 spectral lines", ErrCorruptStream)
	}
	if b.take(1) == 0 {
		for i := range g.TableSelect {
			g.TableSelect[i] = uint8(b.take(5))
		}
		g.Region0Count = uint8(b.take(4))
		g.Region1Count = uint8(b.take(3))
	} else {
		g.BlockType = uint8(b.take(2))
		if g.BlockType == 0 {
			return LayerIIIGranule{}, fmt.Errorf("%w: switched block with no block type", ErrCorruptStream)
		}
		g.MixedBlock = b.take(1) != 0
		for i := range g.TableSelect[:2] {
			g.TableSelect[i] = uint8(b.take(5))
		}
		for i := range g.SubblockGain {
			g.SubblockGain[i] = uint8(b.take(3))
		}
	}
	if mpeg1 {
		g.Preflag = b.take(1) != 0
	}
	g.ScalefacScale = b.take(1) != 0
	g.Count1Table = uint8(b.take(1))
	return g, nil
}
