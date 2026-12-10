package ogg

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/crc"
)

// pageSignature identifies Ogg page headers.
const pageSignature = "OggS"

const (
	oggHeaderSize = 27
	oggContinued  = 0x01
	oggBOS        = 0x02
	oggEOS        = 0x04
	oggMaxPacket  = 4 << 20
)

var errOggPacketLimit = errors.New("packet exceeds Ogg decode limit")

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
	if string(header[:4]) != pageSignature || header[4] != 0 || header[5]&^byte(7) != 0 {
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
		return 0, required(err)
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
		return required(err)
	}
	if crc.ChecksumOgg(p.data[:oggHeaderSize+len(p.laces)+len(p.body)]) != wantCRC {
		return errors.New("invalid Ogg page checksum")
	}
	return nil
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

// pagePacket holds the next borrowed packet of the selected logical stream.
type pagePacket struct {
	Data      []byte
	Granule   int64
	PageEnd   bool
	StreamEnd bool
}

// pageReader assembles packets from one selected logical stream.
type pageReader struct {
	source  io.Reader
	page    oggPage
	serial  uint32
	seq     uint32
	segment int
	offset  int
	pending []byte
}

// newPageReader prepares Ogg packet assembly from source.
func newPageReader(source io.Reader) *pageReader { return &pageReader{source: source} }

// SetSource replaces the reader for the remainder of this logical stream.
func (r *pageReader) SetSource(source io.Reader) { r.source = source }

// Buffered reports unread audio bytes in the current page.
func (r *pageReader) Buffered() int { return len(r.page.body) - r.offset }

// EndOfPage reports whether every segment in the current page was consumed.
func (r *pageReader) EndOfPage() bool { return r.segment == len(r.page.laces) }

// errNoMatchingStream means no identification packet matched on the BOS pages.
var errNoMatchingStream = errors.New("ogg: no matching logical stream")

// SelectStream selects the first logical stream with an identification packet
// accepted by match. Next returns that packet first.
func (r *pageReader) SelectStream(match func([]byte) bool) error {
	for {
		if err := r.page.read(r.source); err != nil {
			return required(err)
		}
		if r.page.flags&oggBOS == 0 {
			return errNoMatchingStream
		}
		if r.page.identificationPacket() && match(r.page.body) {
			r.serial, r.seq = r.page.serial, r.page.seq
			return nil
		}
	}
}

// Next returns a packet whose data is valid until the next call.
func (r *pageReader) Next() (pagePacket, error) {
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
					return pagePacket{}, errOggPacketLimit
				}
				r.pending = append(r.pending, data...)
				data = r.pending
				r.pending = r.pending[:0]
			}
			packet := pagePacket{Data: data, Granule: -1, PageEnd: r.segment-1 == r.page.lastEnd}
			if packet.PageEnd {
				packet.Granule = r.page.granule
				packet.StreamEnd = r.page.flags&oggEOS != 0
			}
			return packet, nil
		}
		rest := r.page.body[start:r.offset]
		if len(rest) > oggMaxPacket-len(r.pending) {
			return pagePacket{}, errOggPacketLimit
		}
		r.pending = append(r.pending, rest...)
		if r.page.flags&oggEOS != 0 {
			if len(r.pending) != 0 {
				return pagePacket{}, io.ErrUnexpectedEOF
			}
			return pagePacket{}, io.EOF
		}
		if err := r.nextPage(); err != nil {
			if len(r.pending) != 0 {
				err = required(err)
			}
			return pagePacket{}, err
		}
	}
}

// NextHeader reads a required header packet from the selected stream.
func (r *pageReader) NextHeader() ([]byte, error) {
	packet, err := r.Next()
	if err != nil {
		return nil, required(err)
	}
	return packet.Data, nil
}

func (r *pageReader) nextPage() error {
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

func required(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
