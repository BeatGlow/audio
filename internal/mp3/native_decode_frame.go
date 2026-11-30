package mp3

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	mpeg1DecodeHeaderBytes    = 4
	mpeg1DecodeReservoirBytes = 511 // The largest 9-bit main_data_begin value.
)

var (
	// ErrMPEG1FrameProfile identifies a frame outside the native parser's
	// MPEG-1 Layer III profile with a listed bitrate.
	ErrMPEG1FrameProfile = errors.New("unsupported native MPEG-1 Layer III frame profile")

	// ErrMPEG1Reservoir identifies a frame that refers to unavailable history.
	ErrMPEG1Reservoir = errors.New("MPEG-1 Layer III main data precedes available history")
)

// MPEG1Frame is the side information and compressed main data needed to
// decode one MPEG-1 Layer III frame. Its granules are indexed by time, then
// channel. MainData starts at the first granule's first scalefactor bit.
type MPEG1Frame struct {
	Bytes         int
	SampleRate    int
	Bitrate       int // Bits per second.
	Channels      int
	ChannelMode   uint8
	ModeExtension uint8
	SCFSI         [2]uint8 // Four reuse flags per channel, in bitstream order.
	Granules      [2][2]MPEG1Granule
	MainData      []byte
	MainDataBits  int // Valid bits in MainData, excluding byte alignment padding.
}

// MPEG1Granule describes one 576-sample interval in one channel.
type MPEG1Granule struct {
	Part23Length     int
	BigValues        int // Count of Huffman-coded spectral pairs.
	GlobalGain       uint8
	ScalefacCompress uint8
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

// MPEG1FrameParser assembles main data from consecutive MPEG-1 Layer III
// frames with listed bitrates. Its zero value starts with empty history.
type MPEG1FrameParser struct {
	history [mpeg1DecodeReservoirBytes]byte
	length  int
}

// Parse reads a frame at the start of input and ignores bytes beyond it.
// The caller advances by the returned frame's Bytes. A frame with a missing
// reservoir is returned alongside ErrMPEG1Reservoir. Its payload becomes
// available to subsequent frames so parsing can resume after a midstream start.
// Other errors leave history unchanged.
func (p *MPEG1FrameParser) Parse(input []byte) (MPEG1Frame, error) {
	frame, sideStart, err := mpeg1DecodeHeader(input)
	if err != nil {
		return MPEG1Frame{}, err
	}
	if len(input) < frame.Bytes {
		return MPEG1Frame{}, io.ErrUnexpectedEOF
	}
	sideBytes := 32
	if frame.Channels == 1 {
		sideBytes = 17
	}
	sideEnd := sideStart + sideBytes
	side := input[sideStart:sideEnd]
	if sideStart != mpeg1DecodeHeaderBytes &&
		mpeg1DecodeCRC(input[2:4], side) != binary.BigEndian.Uint16(input[4:6]) {
		return MPEG1Frame{}, fmt.Errorf("%w: MPEG audio CRC mismatch", ErrCorruptStream)
	}
	back, err := frame.decodeSideInfo(side)
	if err != nil {
		return MPEG1Frame{}, err
	}

	slots := input[sideEnd:frame.Bytes]
	dataBytes := (frame.MainDataBits + 7) / 8
	if dataBytes > back+len(slots) {
		return MPEG1Frame{}, fmt.Errorf("%w: main data extends beyond the frame", ErrCorruptStream)
	}
	if back > p.length {
		p.saveSlots(slots)
		return frame, ErrMPEG1Reservoir
	}

	frame.MainData = make([]byte, dataBytes)
	n := copy(frame.MainData, p.history[p.length-back:p.length])
	copy(frame.MainData[n:], slots)
	p.saveSlots(slots)
	return frame, nil
}

// Reset discards history after a seek or other discontinuity.
func (p *MPEG1FrameParser) Reset() {
	p.length = 0
}

// Only bytes from the main-data slots participate in the back-pointer.
func (p *MPEG1FrameParser) saveSlots(slots []byte) {
	slots = slots[len(slots)-min(len(slots), len(p.history)):]
	keep := min(p.length, len(p.history)-len(slots))
	copy(p.history[:keep], p.history[p.length-keep:p.length])
	copy(p.history[keep:], slots)
	p.length = keep + len(slots)
}

// Header layout, rates, and frame length follow ISO/IEC 11172-3
// sections 2.4.1.3 and 2.4.2.3.
func mpeg1DecodeHeader(input []byte) (MPEG1Frame, int, error) {
	if len(input) < mpeg1DecodeHeaderBytes {
		return MPEG1Frame{}, 0, io.ErrUnexpectedEOF
	}
	if input[0] != 0xff || input[1]&0xe0 != 0xe0 {
		return MPEG1Frame{}, 0, fmt.Errorf("%w: invalid frame sync", ErrCorruptStream)
	}
	version := (input[1] >> 3) & 3
	layer := (input[1] >> 1) & 3
	if version == 1 || layer == 0 {
		return MPEG1Frame{}, 0, fmt.Errorf("%w: reserved version or layer", ErrCorruptStream)
	}
	if version != 3 || layer != 1 {
		return MPEG1Frame{}, 0, ErrMPEG1FrameProfile
	}
	bitrateIndex := input[2] >> 4
	rateIndex := (input[2] >> 2) & 3
	if bitrateIndex == 15 || rateIndex == 3 {
		return MPEG1Frame{}, 0, fmt.Errorf("%w: reserved bitrate or sample rate", ErrCorruptStream)
	}
	if bitrateIndex == 0 {
		return MPEG1Frame{}, 0, ErrMPEG1FrameProfile
	}

	rates := [...]int{44_100, 48_000, 32_000}
	bitrates := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	rate := rates[rateIndex]
	bitrate := bitrates[bitrateIndex] * 1000
	mode := input[3] >> 6
	frame := MPEG1Frame{
		Bytes:         144*bitrate/rate + int((input[2]>>1)&1),
		SampleRate:    rate,
		Bitrate:       bitrate,
		Channels:      2,
		ChannelMode:   mode,
		ModeExtension: (input[3] >> 4) & 3,
	}
	if mode == 3 {
		frame.Channels = 1
	}
	sideStart := mpeg1DecodeHeaderBytes
	if input[1]&1 == 0 {
		sideStart += 2
	}
	return frame, sideStart, nil
}

// ISO/IEC 11172-3 section 2.4.3.1 and Table B.5 specify an MSB-first CRC
// covering the final two header bytes and the entire side information.
func mpeg1DecodeCRC(header, side []byte) uint16 {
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

// Side-information layout follows ISO/IEC 11172-3 section 2.4.1.7.
func (f *MPEG1Frame) decodeSideInfo(side []byte) (int, error) {
	bits := mpeg1SideBits{data: side}
	back := int(bits.take(9))
	if f.Channels == 1 {
		bits.take(5)
	} else {
		bits.take(3)
	}
	for ch := range f.Channels {
		f.SCFSI[ch] = uint8(bits.take(4))
	}
	for gr := range f.Granules {
		for ch := range f.Channels {
			granule, err := bits.granule()
			if err != nil {
				return 0, err
			}
			f.Granules[gr][ch] = granule
			f.MainDataBits += granule.Part23Length
		}
	}
	return back, nil
}

// The caller supplies all 17 or 32 side-information bytes. The fixed-width
// syntax consumes exactly that slice for either window-switching branch.
type mpeg1SideBits struct {
	data []byte
	pos  int
}

func (b *mpeg1SideBits) take(width int) uint16 {
	var value uint16
	for range width {
		bit := (b.data[b.pos/8] >> (7 - b.pos%8)) & 1
		value = value<<1 | uint16(bit)
		b.pos++
	}
	return value
}

func (b *mpeg1SideBits) granule() (MPEG1Granule, error) {
	g := MPEG1Granule{
		Part23Length:     int(b.take(12)),
		BigValues:        int(b.take(9)),
		GlobalGain:       uint8(b.take(8)),
		ScalefacCompress: uint8(b.take(4)),
	}
	if g.BigValues > 288 {
		return MPEG1Granule{}, fmt.Errorf("%w: more than 576 spectral lines", ErrCorruptStream)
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
			return MPEG1Granule{}, fmt.Errorf("%w: switched block with no block type", ErrCorruptStream)
		}
		g.MixedBlock = b.take(1) != 0
		for i := range g.TableSelect[:2] {
			g.TableSelect[i] = uint8(b.take(5))
		}
		for i := range g.SubblockGain {
			g.SubblockGain[i] = uint8(b.take(3))
		}
	}
	g.Preflag = b.take(1) != 0
	g.ScalefacScale = b.take(1) != 0
	g.Count1Table = uint8(b.take(1))
	return g, nil
}
