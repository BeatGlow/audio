// Package flac decodes native FLAC streams for file analysis.
package flac

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"

	core "github.com/BeatGlow/audio/internal/flac"
)

const (
	readSize      = 4 << 10
	metadataLimit = 64 << 20
	frameLimit    = 8 << 20
)

// Decoder decodes native FLAC into signed PCM samples at the stream's bit depth.
// A decoder is for a single pass and must be used by one goroutine at a time.
type Decoder struct {
	source  *input
	reader  *core.Reader
	info    core.StreamInfo
	samples uint64
	frame   core.Frame
}

// Open reads STREAMINFO and skips optional metadata. The caller owns r and
// must keep it open until decoding finishes.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	source := &input{ctx: ctx, reader: r, remaining: metadataLimit}
	buffered := bufio.NewReaderSize(source, readSize)

	header, err := core.ReadStreamHeader(buffered)
	if err != nil {
		return nil, err
	}
	if header.SampleRate == 0 || header.BitDepth < 4 {
		return nil, core.ErrUnsupported
	}

	var block [4]byte
	for last := header.LastMetadata; !last; last = block[0]&0x80 != 0 {
		if _, err := io.ReadFull(buffered, block[:]); err != nil {
			return nil, err
		}
		length := int(binary.BigEndian.Uint32(block[:]) & 0xffffff)
		if _, err := buffered.Discard(length); err != nil {
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}

	source.remaining = frameLimit
	return &Decoder{
		source:  source,
		reader:  core.NewReaderSize(buffered, readSize+8), // Room for one read and a partial word.
		info:    header.StreamInfo,
		samples: header.TotalSamples,
	}, nil
}

// Format reports the number of channels and the native sample depth.
func (d *Decoder) Format() (channels, bitsPerSample int) {
	return d.info.Channels, d.info.BitDepth
}

// Decode calls consume synchronously for each verified block. The outer
// slice holds channels, each with one signed int32 per sample. The slices are
// read-only and valid until consume returns. Decode checks the context between
// blocks and source reads.
func (d *Decoder) Decode(consume func(channels [][]int32)) error {
	var decoded uint64
	for {
		if err := d.source.ctx.Err(); err != nil {
			return err
		}
		err := core.Decode(d.reader, d.info, &d.frame)
		if ctxErr := d.source.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if errors.Is(err, io.EOF) {
			if d.samples != 0 && decoded != d.samples {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
		frame := &d.frame
		if len(frame.Channels) != d.info.Channels || frame.BitsPerSample != d.info.BitDepth || frame.SampleRate != d.info.SampleRate {
			return errors.New("FLAC frame format disagrees with STREAMINFO")
		}
		decoded += uint64(frame.BlockSize)
		if d.samples != 0 && decoded > d.samples {
			return io.ErrUnexpectedEOF
		}
		consume(frame.Channels)
		d.source.remaining = frameLimit
	}
}

type input struct {
	ctx       context.Context
	reader    io.Reader
	remaining int
}

func (r *input) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.remaining <= 0 {
		return 0, errors.New("FLAC decode read limit exceeded")
	}
	n, err := r.reader.Read(p[:min(len(p), readSize, r.remaining)])
	r.remaining -= n
	return n, err
}
