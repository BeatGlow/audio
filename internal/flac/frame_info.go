package flac

import (
	"bytes"
)

// maxFrameHeader bounds a frame header: sync, flags, a 7-byte number, an
// optional 2-byte block size, an optional 2-byte sample rate and the CRC.
const maxFrameHeader = 16

// FrameInfo describes one frame header whose CRC-8 has been verified.
type FrameInfo struct {
	BlockSize  int
	SampleRate int
	BitDepth   int
	Channels   int

	// Variable reports a variable block size stream, where Number counts
	// samples. Otherwise Number counts frames.
	Variable bool
	Number   uint64
}

// HeaderParser reads frame headers from byte slices without decoding the
// frame. It is for use by one goroutine.
type HeaderParser struct {
	reader *Reader
	source bytes.Reader
}

// NewHeaderParser returns a parser with its own scratch space.
func NewHeaderParser() *HeaderParser {
	return &HeaderParser{reader: NewReaderSize(nil, 2*maxFrameHeader)}
}

// Parse reads the frame header at the start of data. It fails when data is
// not a valid frame header, with io.ErrUnexpectedEOF when data ends inside
// the header.
func (p *HeaderParser) Parse(data []byte, info StreamInfo) (FrameInfo, error) {
	p.source.Reset(data[:min(len(data), maxFrameHeader)])
	p.reader.Reset(&p.source)
	h, err := readFrameHeader(p.reader, info)
	if err != nil {
		return FrameInfo{}, err
	}
	return FrameInfo{
		BlockSize: h.blockSize, SampleRate: h.sampleRate, BitDepth: h.depth, Channels: h.channels,
		Variable: h.variable, Number: h.number,
	}, nil
}
