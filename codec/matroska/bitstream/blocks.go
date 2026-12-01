package bitstream

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math/bits"

	"github.com/BeatGlow/audio"
)

// Matroska block lacing describes up to 256 frames without copying payloads.
type matroskaBlockFrames struct {
	sizes       [256]int64
	next, count int
	pos         int64
	padding     int64
	variable    *matroskaLaceReader
}

// Keep one bounded buffer for variable lace headers. Most blocks are unlaced,
// so allocate it only when the stream needs it.
type matroskaLaceReader struct {
	input  io.SectionReader
	buffer *bufio.Reader
}

func (c *matroskaPacketCursor) nextBlock() error {
	for c.pos < c.segment.end {
		if c.cluster.end == 0 || c.pos == c.cluster.end {
			el, err := c.readElement(c.pos, c.segment.end)
			if err != nil {
				return err
			}
			if c.segment.unknown && matroskaRootElement(el.id) {
				return io.EOF
			}
			if el.id == matroskaCluster {
				c.cluster, c.pos = el, el.body
				continue
			}
			if el.unknown {
				return audio.ErrUnsupportedFormat
			}
			c.cluster, c.pos = matroskaElement{}, el.end
			continue
		}
		el, err := c.readElement(c.pos, c.cluster.end)
		if err != nil {
			return err
		}
		if c.cluster.unknown && (matroskaSegmentChild(el.id) || matroskaRootElement(el.id)) {
			c.cluster = matroskaElement{}
			continue
		}
		if el.unknown {
			return audio.ErrUnsupportedFormat
		}
		offset := c.pos
		c.pos = el.end
		switch el.id {
		case matroskaSimpleBlock:
			err = c.readBlock(el, matroskaElement{})
		case matroskaBlockGroup:
			err = c.readBlockGroup(el)
		}
		if err != nil {
			return err
		}
		if c.lace.next < c.lace.count {
			c.blockOffset = offset
			return nil
		}
	}
	return io.EOF
}

func (c *matroskaPacketCursor) readElement(offset, limit int64) (matroskaElement, error) {
	return readMatroskaElementWithHeader(c.input, c.header[:], offset, limit)
}

func (c *matroskaPacketCursor) readBlockGroup(group matroskaElement) error {
	var block, padding matroskaElement
	for pos := group.body; pos < group.end; {
		el, err := c.readElement(pos, group.end)
		if err != nil {
			return err
		}
		if el.unknown {
			return audio.ErrUnsupportedFormat
		}
		switch el.id {
		case matroskaBlock:
			if block.id != 0 {
				return errors.New("matroska BlockGroup has multiple Blocks")
			}
			block = el
		case matroskaDiscardPadding:
			if padding.id != 0 {
				return errors.New("matroska BlockGroup has multiple DiscardPadding elements")
			}
			padding = el
		}
		pos = el.end
	}
	if block.id == 0 {
		return errors.New("matroska BlockGroup is missing its Block")
	}
	return c.readBlock(block, padding)
}

func (c *matroskaPacketCursor) readBlock(block matroskaElement, padding matroskaElement) error {
	header := c.header[:] // TrackNumber VINT, signed relative timestamp, flags.
	length := block.end - block.body
	if length < 4 {
		return io.ErrUnexpectedEOF
	}
	// Most TrackNumbers occupy one byte. Skip other tracks after reading
	// only the block prefix, regardless of lacing or media payload size.
	if _, err := c.input.ReadAt(header[:4], block.body); err != nil {
		return matroskaShortRead(err)
	}
	width := bits.LeadingZeros8(header[0]) + 1
	if width > 8 || int64(width+3) > length {
		return io.ErrUnexpectedEOF
	}
	if width > 1 {
		if _, err := c.input.ReadAt(header[4:width+3], block.body+4); err != nil {
			return matroskaShortRead(err)
		}
	}
	track, _ := matroskaVINT(header[:width], true)
	if track == 0 {
		return errors.New("matroska block has track number zero")
	}
	if track != c.track.id {
		return nil
	}

	frames := &c.lace
	frames.next, frames.count = 0, 1
	frames.padding = 0
	frames.pos = block.body + int64(width+3)
	if padding.id != 0 {
		raw, err := readMatroskaPacketUint(c.input, padding)
		if err != nil {
			return matroskaShortRead(err)
		}
		shift := 64 - 8*(padding.end-padding.body)
		frames.padding = int64(raw<<shift) >> shift
	}
	mode := header[width+2] & 6
	if mode == 0 {
		frames.sizes[0] = block.end - frames.pos
		return matroskaFrameSize(frames.sizes[0])
	}
	return frames.readLace(c.input, block.end, mode, header[:1])
}

// RFC 9559 section 10.3 defines Xiph, fixed-size, and EBML lacing.
func (f *matroskaBlockFrames) readLace(source io.ReaderAt, end int64, mode byte, scratch []byte) error {
	if f.pos == end {
		return io.ErrUnexpectedEOF
	}
	var count byte
	var r *bufio.Reader
	if mode == 4 {
		// Fixed lacing needs only the frame count. Leave the payload unread.
		if _, err := source.ReadAt(scratch, f.pos); err != nil {
			return matroskaShortRead(err)
		}
		count = scratch[0]
	} else {
		if f.variable == nil {
			f.variable = &matroskaLaceReader{}
			f.variable.buffer = bufio.NewReaderSize(&f.variable.input, 256)
		}
		input := &f.variable.input
		*input = *io.NewSectionReader(source, f.pos, end-f.pos)
		r = f.variable.buffer
		r.Reset(input)
		value, err := r.ReadByte()
		if err != nil {
			return matroskaShortRead(err)
		}
		count = value
	}
	if count == 0 {
		return errors.New("matroska lace must contain at least two frames")
	}
	f.count = int(count) + 1
	if mode == 4 {
		total := end - f.pos - 1
		size := total / int64(f.count)
		if total%int64(f.count) != 0 {
			return errors.New("matroska fixed lace has unequal frame sizes")
		}
		if err := matroskaFrameSize(size); err != nil {
			return err
		}
		f.pos++
		for i := range f.count {
			f.sizes[i] = size
		}
		return nil
	}

	var total, previous int64
	for i := range f.count - 1 {
		var size int64
		switch mode {
		case 2:
			for {
				value, err := r.ReadByte()
				if err != nil {
					return matroskaShortRead(err)
				}
				size += int64(value)
				if size > maxMatroskaPacket {
					return errPacketLimit
				}
				if value != 255 {
					break
				}
			}
		case 6:
			value, width, err := readMatroskaLaceVINT(r)
			if err != nil {
				return err
			}
			size = value
			if i != 0 {
				bias := (int64(1) << (7*width - 1)) - 1
				size = previous + value - bias
			}
		}
		if err := matroskaFrameSize(size); err != nil {
			return err
		}
		f.sizes[i], previous = size, size
		total += size
	}
	read, err := f.variable.input.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	f.pos += read - int64(r.Buffered())
	f.sizes[f.count-1] = end - f.pos - total
	return matroskaFrameSize(f.sizes[f.count-1])
}

func readMatroskaLaceVINT(r *bufio.Reader) (int64, int, error) {
	first, err := r.ReadByte()
	if err != nil {
		return 0, 0, matroskaShortRead(err)
	}
	width := bits.LeadingZeros8(first) + 1
	if width > 8 {
		return 0, 0, errors.New("invalid Matroska lace VINT")
	}
	value := int64(first & (0xff >> width))
	for range width - 1 {
		next, err := r.ReadByte()
		if err != nil {
			return 0, 0, matroskaShortRead(err)
		}
		value = value<<8 | int64(next)
	}
	return value, width, nil
}

func matroskaFrameSize(size int64) error {
	if size <= 0 {
		return fmt.Errorf("invalid Matroska frame size %d: %w", size, io.ErrUnexpectedEOF)
	}
	if size > maxMatroskaPacket {
		return errPacketLimit
	}
	return nil
}

func matroskaShortRead(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
