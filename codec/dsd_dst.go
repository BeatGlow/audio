package codec

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
)

const (
	sacdRate            = 2822400
	sacdFramesPerSecond = 75
	sacdFrameBytes      = sacdRate / sacdFramesPerSecond / 8
	maxDSTFrameBytes    = 65536
)

func readDSTForm(file io.ReaderAt, chunk dffChunk, header dsdHeader) (dsdHeader, error) {
	if !header.compressed || header.rate != sacdRate || len(header.layout) < 1 || len(header.layout) > 6 {
		return dsdHeader{}, fmt.Errorf("%w: DST requires DSD64 and 1 to 6 channels", audio.ErrUnsupportedFormat)
	}
	info, err := readDFFChunk(file, chunk.start, chunk.end)
	if err != nil {
		return dsdHeader{}, err
	}
	var data [6]byte
	if info.name != "FRTE" || info.end-info.start != int64(len(data)) {
		return dsdHeader{}, fmt.Errorf("%w: invalid DSDIFF DST frame information", audio.ErrUnsupportedFormat)
	}
	if _, err := file.ReadAt(data[:], info.start); err != nil {
		return dsdHeader{}, err
	}
	if binary.BigEndian.Uint16(data[4:]) != sacdFramesPerSecond {
		return dsdHeader{}, fmt.Errorf("%w: unsupported DST frame rate", audio.ErrUnsupportedFormat)
	}
	header.samples = uint64(binary.BigEndian.Uint32(data[:])) * sacdFrameBytes * 8
	header.data, header.dstEnd = info.next, chunk.end
	return header, nil
}

type dstDSDReader struct {
	input                    *dsdStreamHeader
	decode                   func(*byte, uintptr, uint32, *byte, uintptr, *uint32) int32
	channels                 uint32
	end                      int64
	compressed, raw, pending []byte
}

func openDSTDSD(input io.Reader, header dsdHeader) (io.Reader, error) {
	api, err := loadScarletBook()
	if err != nil {
		return nil, err
	}
	channels := len(header.layout)
	return &dstDSDReader{
		input:  &dsdStreamHeader{input: input, offset: header.data},
		decode: api.dstDecode, channels: uint32(channels), end: header.dstEnd,
		compressed: make([]byte, maxDSTFrameBytes), raw: make([]byte, channels*sacdFrameBytes),
	}, nil
}

func (r *dstDSDReader) Read(p []byte) (int, error) {
	for len(r.pending) == 0 {
		if r.input.offset == r.end {
			return 0, io.EOF
		}
		chunk, err := readDFFChunk(r.input, r.input.offset, r.end)
		if err != nil {
			return 0, err
		}
		if chunk.name == "DSTF" {
			size := chunk.end - chunk.start
			if size < 1 || size > int64(len(r.compressed)) {
				return 0, fmt.Errorf("%w: invalid DST frame size %d", audio.ErrUnsupportedFormat, size)
			}
			if _, err := r.input.ReadAt(r.compressed[:size], chunk.start); err != nil {
				return 0, err
			}
			var rule uint32
			if status := r.decode(&r.compressed[0], uintptr(size), r.channels, &r.raw[0], uintptr(len(r.raw)), &rule); status != 0 {
				return 0, fmt.Errorf("decode DST frame: Scarletbook status %d, rule %d", status, rule)
			}
			r.pending = r.raw
		}
		if _, err := r.input.ReadAt(nil, chunk.next); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
