package asf

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
)

// asfBytes reads byte-aligned ASF fields and latches a bounds failure.
type asfBytes struct {
	remaining []byte
	short     bool
}

func (c *asfBytes) take(n uint32) []byte {
	if c.short || uint64(n) > uint64(len(c.remaining)) {
		c.short = true
		return nil
	}
	result := c.remaining[:n]
	c.remaining = c.remaining[n:]
	return result
}

func (c *asfBytes) byte() byte {
	if b := c.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (c *asfBytes) word() uint16 {
	if b := c.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (c *asfBytes) dword() uint32 {
	if b := c.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (c *asfBytes) variable(code byte) uint32 {
	switch code & 3 {
	case 1:
		return uint32(c.byte())
	case 2:
		return uint32(c.word())
	case 3:
		return c.dword()
	default:
		return 0
	}
}

// PacketReader walks selected ASF payloads and reconstructs codec blocks.
type PacketReader struct {
	body       *io.SectionReader
	data       *bufio.Reader
	stream     byte
	blockAlign uint32
	packet     []byte
	minSize    int
	maxSize    int
	fields     asfBytes
	properties byte
	lengthType byte
	left       int
	packed     []byte
	objectID   uint32
	objectLen  uint32
	object     []byte
}

// OpenPackets opens the packet stream described by header.
func OpenPackets(src io.ReaderAt, size int64, info Header) (*PacketReader, error) {
	if info.StreamNumber == 0 || len(info.CodecConfig) < 14 {
		return nil, ErrUnsupported
	}
	if info.encrypted || info.spread > 1 {
		return nil, fmt.Errorf("%w: encrypted or interleaved ASF stream", ErrUnsupported)
	}
	if info.maxPacketSize == 0 {
		return nil, fmt.Errorf("missing ASF data packet size")
	}
	var data [asfDataHeader]byte
	if err := asfReadAt(src, data[:], info.dataOffset); err != nil {
		return nil, err
	}
	if string(data[:16]) != asfDataGUID {
		return nil, fmt.Errorf("missing ASF Data Object")
	}
	available := size - info.dataOffset
	length := binary.LittleEndian.Uint64(data[16:])
	if length == 0 && info.broadcast {
		length = uint64(available)
	}
	if length < asfDataHeader || length > uint64(available) {
		return nil, fmt.Errorf("invalid ASF Data Object length %d", length)
	}
	body := io.NewSectionReader(src, info.dataOffset+asfDataHeader, int64(length)-asfDataHeader)
	return &PacketReader{
		body:       body,
		data:       bufio.NewReader(body),
		stream:     info.StreamNumber,
		blockAlign: uint32(binary.LittleEndian.Uint16(info.CodecConfig[12:])),
		minSize:    info.minPacketSize,
		maxSize:    info.maxPacketSize,
	}, nil
}

// CodecBlockBytes returns the size of one codec block in bytes.
func (p *PacketReader) CodecBlockBytes() int { return int(p.blockAlign) }

// Clone preserves the packet cursor and buffered payloads and fragments.
func (p *PacketReader) Clone() *PacketReader {
	next := *p
	body := *p.body
	_, _ = body.Seek(-int64(p.data.Buffered()), io.SeekCurrent)
	next.body = &body
	next.data = bufio.NewReader(next.body)
	next.packet = nil
	next.fields.remaining = nil
	if p.left != 0 {
		next.fields.remaining = slices.Clone(p.fields.remaining)
	}
	next.packed = slices.Clone(p.packed)
	next.object = nil
	if p.objectLen != 0 {
		next.object = slices.Clone(p.object)
	}
	return &next
}

// next returns a selected media object, borrowed until the next call.
// Next returns the next complete codec block.
func (p *PacketReader) Next(ctx context.Context) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(p.packed) > 0 {
			length := int(p.packed[0])
			if length == 0 || length > len(p.packed)-1 {
				return nil, fmt.Errorf("invalid ASF compressed payload length")
			}
			value := p.packed[1 : 1+length]
			p.packed = p.packed[1+length:]
			return value, nil
		}
		if p.left == 0 {
			if err := p.readPacket(); err != nil {
				if err == io.EOF && p.objectLen > 0 {
					err = io.ErrUnexpectedEOF
				}
				return nil, err
			}
		}
		data, err := p.payload()
		if err != nil || data != nil {
			return data, err
		}
	}
}

// packetHeaderOffset locates Length Type Flags after the optional ASF
// error-correction header (ASF 5.2.1).
func packetHeaderOffset(first byte) (int, error) {
	if first&0x80 == 0 {
		return 0, nil
	}
	if first&0x70 != 0 {
		return 0, fmt.Errorf("%w: ASF packet error correction", ErrUnsupported)
	}
	return 1 + int(first&15), nil
}

// packetSize reads the variable-length prefix without consuming bytes from the
// next packet. For fixed-size files the File Properties Object gives the stride.
func (p *PacketReader) packetSize() (int, error) {
	if p.minSize == p.maxSize {
		return p.minSize, nil
	}
	first, err := p.data.Peek(1)
	if err != nil {
		return 0, err
	}
	offset, err := packetHeaderOffset(first[0])
	if err != nil {
		return 0, err
	}
	flags, err := p.data.Peek(offset + 2)
	if err != nil {
		return 0, io.ErrUnexpectedEOF
	}
	lengthType := flags[offset] >> 5 & 3
	if lengthType == 0 {
		return 0, fmt.Errorf("missing length in variable-size ASF packet")
	}
	width := 1 << (lengthType - 1)
	header, err := p.data.Peek(offset + 2 + width)
	if err != nil {
		return 0, io.ErrUnexpectedEOF
	}
	fields := asfBytes{remaining: header[offset+2:]}
	length := fields.variable(lengthType)
	if length < uint32(p.minSize) || length > uint32(p.maxSize) ||
		length < uint32(len(header)+6) {
		return 0, fmt.Errorf("invalid variable ASF packet length %d", length)
	}
	return int(length), nil
}

func (p *PacketReader) readPacket() error {
	size, err := p.packetSize()
	if err != nil {
		return err
	}
	if p.packet == nil {
		p.packet = make([]byte, p.maxSize)
	}
	packet := p.packet[:size]
	if _, err := io.ReadFull(p.data, packet); err != nil {
		if err == io.EOF && p.minSize != p.maxSize {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	offset, err := packetHeaderOffset(packet[0])
	if err != nil {
		return err
	}
	c := asfBytes{remaining: packet}
	c.take(uint32(offset))
	flags, properties := c.byte(), c.byte()
	packetLength := c.variable(flags >> 5)
	c.variable(flags >> 1) // Sequence.
	padding := c.variable(flags >> 3)
	c.take(6) // Send time and duration.
	p.left, p.lengthType = 1, 0
	if flags&1 != 0 {
		count := c.byte()
		p.left, p.lengthType = int(count&63), count>>6
		if p.lengthType == 0 || p.left == 0 {
			return fmt.Errorf("invalid ASF multiple-payload header")
		}
	}
	if packetLength == 0 {
		packetLength = uint32(len(packet))
	}
	headerLength := uint32(len(packet) - len(c.remaining))
	if c.short || properties>>6 != 1 || packetLength > uint32(len(packet)) ||
		padding > packetLength || packetLength-padding < headerLength {
		return fmt.Errorf("invalid ASF packet header")
	}
	c.remaining = c.remaining[:packetLength-padding-headerLength]
	p.fields, p.properties = c, properties
	return nil
}

func (p *PacketReader) payload() ([]byte, error) {
	p.left--
	c := &p.fields
	stream := c.byte() & 127
	number, offset := c.variable(p.properties>>4), c.variable(p.properties>>2)
	replicated := c.take(c.variable(p.properties))
	length := uint32(len(c.remaining))
	if p.lengthType != 0 {
		length = c.variable(p.lengthType)
	}
	data := c.take(length)
	if c.short {
		return nil, io.ErrUnexpectedEOF
	}
	if stream != p.stream {
		return nil, nil
	}
	if len(replicated) == 1 {
		if p.objectLen != 0 || len(data) == 0 {
			return nil, fmt.Errorf("invalid ASF compressed payload")
		}
		p.packed = data
		return nil, nil
	}
	return p.fragment(number, offset, replicated, data)
}

func (p *PacketReader) fragment(number, offset uint32, replicated, data []byte) ([]byte, error) {
	if len(replicated) != 0 && len(replicated) < 8 {
		return nil, fmt.Errorf("invalid ASF replicated data")
	}
	size := p.objectLen
	if len(replicated) >= 8 {
		size = binary.LittleEndian.Uint32(replicated)
	} else if size == 0 {
		size = p.blockAlign
	}
	if offset == 0 && p.objectLen == 0 && size == uint32(len(data)) && size != 0 {
		return data, nil
	}
	if size == 0 || size > asfMaxObject || offset > size || uint64(len(data)) > uint64(size-offset) {
		return nil, fmt.Errorf("invalid ASF media object size")
	}
	if offset == 0 && p.objectLen == 0 {
		p.objectID, p.objectLen = number, size
		p.object = p.object[:0]
	}
	if number != p.objectID || size != p.objectLen || uint32(len(p.object)) != offset {
		return nil, fmt.Errorf("out-of-order ASF media object fragment")
	}
	p.object = append(p.object, data...)
	if uint32(len(p.object)) == p.objectLen {
		p.objectLen = 0
		return p.object, nil
	}
	return nil, nil
}
