package codec

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
)

const (
	oggSignature      = "OggS"
	oggHeaderSize     = 27
	oggContinued      = 0x01
	oggBOS            = 0x02
	oggEOS            = 0x04
	oggMaxPacket      = 4 << 20
	oggMaxHeaderBytes = 8 << 20
)

var errOggPacketLimit = errors.New("packet exceeds Ogg decode limit")

// Ogg uses the non-reflected CRC-32 polynomial with no initial or final XOR.
var oggCRCTable = func() [8][256]uint32 {
	var table [8][256]uint32
	for i := range table[0] {
		crc := uint32(i) << 24
		for range 8 {
			high := crc >> 31
			crc <<= 1
			if high != 0 {
				crc ^= 0x04c11db7
			}
		}
		table[0][i] = crc
	}
	// Table n includes the contribution from n following zero bytes.
	for n := 1; n < len(table); n++ {
		for i, crc := range table[n-1] {
			table[n][i] = crc<<8 ^ table[0][byte(crc>>24)]
		}
	}
	return table
}()

type oggPage struct {
	data    [oggPageBodyStart + oggMaxSegments*oggSegmentBytes]byte
	laces   []byte
	body    []byte
	lastEnd int
	flags   byte
	serial  uint32
	seq     uint32
	granule int64
}

func (p *oggPage) readHeader(r io.Reader) (uint32, error) {
	header := p.data[:oggHeaderSize]
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, err
	}
	if string(header[:4]) != oggSignature || header[4] != 0 || header[5]&^byte(7) != 0 {
		return 0, errors.New("invalid Ogg page header")
	}
	p.flags = header[5]
	p.granule = int64(binary.LittleEndian.Uint64(header[6:14]))
	p.serial = binary.LittleEndian.Uint32(header[14:18])
	p.seq = binary.LittleEndian.Uint32(header[18:22])
	wantCRC := binary.LittleEndian.Uint32(header[22:26])
	clear(header[22:26])
	bodyStart := oggHeaderSize + int(header[26])
	p.laces = p.data[oggHeaderSize:bodyStart]
	if _, err := io.ReadFull(r, p.laces); err != nil {
		return 0, oggRequired(err)
	}
	size := 0
	p.lastEnd = -1
	for i, lace := range p.laces {
		size += int(lace)
		if lace < 255 {
			p.lastEnd = i
		}
	}
	if p.flags&oggEOS != 0 && p.lastEnd != len(p.laces)-1 {
		return 0, io.ErrUnexpectedEOF
	}
	p.body = p.data[bodyStart : bodyStart+size]
	return wantCRC, nil
}

func (p *oggPage) read(r io.Reader) error {
	wantCRC, err := p.readHeader(r)
	if err != nil {
		return err
	}
	if _, err := io.ReadFull(r, p.body); err != nil {
		return oggRequired(err)
	}
	if oggCRC(p.data[:oggHeaderSize+len(p.laces)+len(p.body)]) != wantCRC {
		return errors.New("invalid Ogg page checksum")
	}
	return nil
}

func oggCRC(page []byte) uint32 {
	var crc uint32
	// Fold eight bytes with independent table lookups to shorten the
	// dependency chain on the CRC register.
	for len(page) >= 8 {
		crc ^= binary.BigEndian.Uint32(page)
		crc = oggCRCTable[7][byte(crc>>24)] ^
			oggCRCTable[6][byte(crc>>16)] ^
			oggCRCTable[5][byte(crc>>8)] ^
			oggCRCTable[4][byte(crc)] ^
			oggCRCTable[3][page[4]] ^
			oggCRCTable[2][page[5]] ^
			oggCRCTable[1][page[6]] ^
			oggCRCTable[0][page[7]]
		page = page[8:]
	}
	for _, value := range page {
		crc = crc<<8 ^ oggCRCTable[0][byte(crc>>24)^value]
	}
	return crc
}

// Each supported Ogg mapping places its identification packet alone on its BOS page.
func (p *oggPage) identificationPacket() bool {
	if p.flags&oggContinued != 0 || p.lastEnd < 0 || p.lastEnd != len(p.laces)-1 {
		return false
	}
	for _, lace := range p.laces[:p.lastEnd] {
		if lace != 255 {
			return false
		}
	}
	return true
}

func inspectOggIdentification(packet []byte) SourceFormat {
	switch {
	case len(packet) >= 19 && string(packet[:8]) == "OpusHead" && packet[8]&0xf0 == 0 && packet[9] != 0:
		return sourceFormat(CodecOpus, 48000)
	case len(packet) >= 5 && string(packet[:5]) == "\x7fFLAC":
		header, err := readOggFLACStreamInfo(packet)
		if err == nil && header.MinBlockSize >= 16 && header.MaxBlockSize >= 16 {
			return sourceFormat(CodecFLAC, header.SampleRate)
		}
		return SourceFormat{}
	default:
		return inspectVorbisIdentification(packet)
	}
}

type oggPacket struct {
	data      []byte
	granule   int64
	pageEnd   bool
	streamEnd bool
}

type oggPackets struct {
	source  io.Reader
	page    oggPage
	serial  uint32
	seq     uint32
	segment int
	offset  int
	pending []byte
}

func (r *oggPackets) selectAudio(registered func(string) bool) (SourceFormat, error) {
	for {
		if err := r.page.read(r.source); err != nil {
			return SourceFormat{}, oggRequired(err)
		}
		if r.page.flags&oggBOS == 0 {
			return SourceFormat{}, audio.ErrUnsupportedFormat
		}
		if !r.page.identificationPacket() {
			continue
		}
		if format := inspectOggIdentification(r.page.body); format.Codec != "" && (registered == nil || registered(format.Codec)) {
			r.serial, r.seq = r.page.serial, r.page.seq
			return format, nil
		}
	}
}

func (r *oggPackets) next() (oggPacket, error) {
	for {
		start := r.offset
		for r.segment < len(r.page.laces) {
			lace := r.page.laces[r.segment]
			r.segment++
			r.offset += int(lace)
			if lace == 255 {
				continue
			}
			data := r.page.body[start:r.offset]
			if len(r.pending) != 0 {
				if len(data) > oggMaxPacket-len(r.pending) {
					return oggPacket{}, errOggPacketLimit
				}
				r.pending = append(r.pending, data...)
				data = r.pending
				r.pending = r.pending[:0]
			}
			packet := oggPacket{data: data, granule: -1, pageEnd: r.segment-1 == r.page.lastEnd}
			if packet.pageEnd {
				packet.granule = r.page.granule
				packet.streamEnd = r.page.flags&oggEOS != 0
			}
			return packet, nil
		}
		rest := r.page.body[start:r.offset]
		if len(rest) > oggMaxPacket-len(r.pending) {
			return oggPacket{}, errOggPacketLimit
		}
		r.pending = append(r.pending, rest...)
		if r.page.flags&oggEOS != 0 {
			if len(r.pending) != 0 {
				return oggPacket{}, io.ErrUnexpectedEOF
			}
			return oggPacket{}, io.EOF
		}
		if err := r.nextPage(); err != nil {
			if len(r.pending) != 0 {
				err = oggRequired(err)
			}
			return oggPacket{}, err
		}
	}
}

func (r *oggPackets) nextPage() error {
	for {
		if err := r.page.read(r.source); err != nil {
			return err
		}
		if r.page.serial != r.serial {
			continue
		}
		if r.page.seq != r.seq+1 || r.page.flags&oggBOS != 0 ||
			(r.page.flags&oggContinued != 0) != (len(r.pending) != 0) {
			return errors.New("invalid Ogg page sequence or packet continuation")
		}
		r.seq = r.page.seq
		r.segment, r.offset = 0, 0
		return nil
	}
}

func oggRequired(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
