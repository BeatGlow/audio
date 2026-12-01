package bitstream

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/header"
	"github.com/BeatGlow/audio/internal/dsd"
)

const (
	maxDSTFrameBytes = 65536
)

type dstDSDReader struct {
	input                    *dsdStreamHeader
	channels                 int
	end                      int64
	compressed, raw, pending []byte
}

func openDSTDSD(input io.Reader, info dsdHeader) (io.Reader, error) {
	channels := len(info.layout)
	return &dstDSDReader{
		input:      &dsdStreamHeader{input: input, offset: info.Data},
		channels:   channels,
		end:        info.DSTEnd,
		compressed: make([]byte, maxDSTFrameBytes), raw: make([]byte, channels*header.DSTFrameBytes),
	}, nil
}

func (r *dstDSDReader) Read(p []byte) (int, error) {
	for len(r.pending) == 0 {
		if r.input.offset == r.end {
			return 0, io.EOF
		}
		chunk, err := header.ReadChunk(r.input, r.input.offset, r.end)
		if err != nil {
			return 0, err
		}
		if chunk.Name == "DSTF" {
			size := chunk.End - chunk.Start
			if size < 1 || size > int64(len(r.compressed)) {
				return 0, fmt.Errorf("%w: invalid DST frame size %d", audio.ErrUnsupportedFormat, size)
			}
			if _, err := r.input.ReadAt(r.compressed[:size], chunk.Start); err != nil {
				return 0, err
			}
			decoded, err := dsd.DecodeDSTFrame(r.compressed[:size], r.channels)
			if err != nil {
				return 0, fmt.Errorf("decode DST frame: %w", err)
			}
			copy(r.raw, decoded)
			r.pending = r.raw
		}
		if _, err := r.input.ReadAt(nil, chunk.Next); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
