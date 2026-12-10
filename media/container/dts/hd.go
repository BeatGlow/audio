package dts

import (
	"encoding/binary"
	"io"
	"math"
)

// DTS-HD file chunks. Every chunk is an eight-character name, a big-endian
// 64-bit payload size and the payload.
const (
	chunkHeaderSize = 16
	chunkStream     = "STRMDATA"
	chunkAudio      = "AUPR-HDR"

	// audioHeaderSize is the part of the AUPR-HDR payload read: three bytes
	// of flags, the sampling rate (24 bits), the frame count (32 bits), the
	// samples per frame (16), the original sample count (40), the channel
	// mask (16) and the initial padding in samples (16).
	audioHeaderSize = 21

	maxAudioHeader = 1 << 16
)

// hdHeader is what the chunks before the stream tell.
type hdHeader struct {
	start, end int64 // The stream's extent. end is -1 when the file's size decides.
	audio      bool  // AUPR-HDR was present.
	rate       int
	duration   int64 // Frames times samples per frame: the stream's length with padding.
	samples    int64 // The original sample count, or zero.
	padding    int64 // Initial padding in samples.
}

// readChunks walks the chunks of a DTS-HD file from its start, which src
// has not consumed, up to the start of the stream data, and leaves src
// there. The input's size, when known, bounds a stream chunk that claims
// more.
func readChunks(src *source, size int64) (hdHeader, error) {
	var h hdHeader
	for {
		b, err := src.peek(chunkHeaderSize)
		if err != nil {
			return h, errorf("%w", err)
		}
		if len(b) < chunkHeaderSize {
			return h, errorf("%w: no stream data chunk", io.ErrUnexpectedEOF)
		}
		name := string(b[:8])
		n := binary.BigEndian.Uint64(b[8:])
		if n > math.MaxInt64/4 {
			return h, errorf("invalid chunk size for %q", name)
		}
		payload := int64(n)
		if err := src.skip(chunkHeaderSize); err != nil {
			return h, errorf("%w", err)
		}
		switch name {
		case chunkStream:
			h.start = src.pos()
			h.end = h.start + payload
			if size >= 0 && h.end > size {
				h.end = size
			}
			return h, nil
		case chunkAudio:
			if payload >= audioHeaderSize && payload <= maxAudioHeader {
				p, err := src.peek(int(payload))
				if err != nil || int64(len(p)) < payload {
					return h, errorf("%w: truncated %s chunk", io.ErrUnexpectedEOF, chunkAudio)
				}
				h.parseAudio(p)
			}
		}
		if err := src.skip(payload); err != nil {
			return h, errorf("%w: chunk %q", err, name)
		}
	}
}

func (h *hdHeader) parseAudio(p []byte) {
	h.rate = int(p[3])<<16 | int(p[4])<<8 | int(p[5])
	frames := int64(binary.BigEndian.Uint32(p[6:]))
	perFrame := int64(binary.BigEndian.Uint16(p[10:]))
	h.duration = frames * perFrame
	h.samples = int64(binary.BigEndian.Uint32(p[12:]))<<8 | int64(p[16])
	h.padding = int64(binary.BigEndian.Uint16(p[19:]))
	h.audio = h.rate > 0
}
