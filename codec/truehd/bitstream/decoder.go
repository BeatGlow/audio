// Package bitstream reads standalone Dolby TrueHD streams.
package bitstream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/codec/truehd/header"
	"github.com/BeatGlow/audio/internal/truehd"
)

// Decoder reads native PCM from a standalone TrueHD stream.
type Decoder struct {
	ctx         context.Context
	input       *bufio.Reader
	packet      []byte
	decoder     truehd.Decoder
	first       audio.Buffer[int32]
	primedBytes int
	failed      error
}

// Open skips an optional timestamp and primes the first TrueHD block.
func Open(ctx context.Context, input io.Reader) (*Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d := &Decoder{
		ctx: ctx, input: bufio.NewReader(input), packet: make([]byte, header.MaxAccessUnitSize),
	}
	prefix, err := d.input.Peek(header.StreamPrefixSize)
	if err != nil && err != io.EOF {
		return nil, err
	}
	offset, ok := header.StreamOffset(prefix)
	if !ok {
		return nil, audio.ErrUnsupportedFormat
	}
	if _, err := d.input.Discard(offset); err != nil {
		return nil, err
	}
	d.first, err = d.next()
	if err != nil {
		return nil, err
	}
	return d, nil
}

// OpenDecoder opens a standalone TrueHD stream with playback metadata.
func OpenDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return pcm.OpenPCM(ctx, input, cfg, header.Identifier, Open, nil, nil)
}

// PCMFormat returns the native PCM format.
func (d *Decoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

// Close leaves the stream open for the caller.
func (d *Decoder) Close() error { return nil }

// BufferedInput reports bytes pending in the access unit and input buffers.
func (d *Decoder) BufferedInput() int { return d.input.Buffered() + d.primedBytes }

// NextBlock decodes the next access unit.
func (d *Decoder) NextBlock() (audio.Buffer[int32], error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.first != nil {
		block := d.first
		d.first = nil
		d.primedBytes = 0
		return block, nil
	}
	if d.failed != nil {
		return nil, d.failed
	}
	block, err := d.next()
	d.primedBytes = 0
	d.failed = err
	return block, err
}

func (d *Decoder) next() (audio.Buffer[int32], error) {
	packet, err := header.ReadUnit(d.input, d.packet)
	if err != nil {
		return nil, err
	}
	d.primedBytes = len(packet)
	block, err := d.decoder.Decode(packet)
	if errors.Is(err, header.ErrUnsupported) {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return block, err
}
