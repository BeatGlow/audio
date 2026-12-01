// Package bitstream reads standalone AC-3 and E-AC-3 streams.
package bitstream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/header"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/dolby"
)

// Decoder reads native PCM from a standalone Dolby Digital stream.
type Decoder struct {
	ctx          context.Context
	input        *bufio.Reader
	enhanced     bool
	packet       []byte
	decoder      *dolby.Decoder
	first        audio.Buffer[float32]
	primedBytes  int
	failed       error
	lookaheadErr error
}

// Open primes the decoder using the stream's first complete frame.
func Open(ctx context.Context, input io.Reader, enhanced bool) (*Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	size := header.MaxSyncframeSize
	if enhanced {
		size *= 2
	}
	d := &Decoder{ctx: ctx, input: bufio.NewReader(input), enhanced: enhanced, packet: make([]byte, size)}
	packet, err := d.readPacket()
	if err != nil {
		return nil, codecError(err)
	}
	d.decoder, err = dolby.NewDecoder(packet, enhanced)
	if err != nil {
		return nil, codecError(err)
	}
	d.first, err = d.decoder.Decode(packet)
	if err != nil {
		return nil, codecError(err)
	}
	d.primedBytes = len(packet)
	return d, nil
}

// OpenDecoder opens the registered Dolby Digital stream with playback metadata.
func OpenDecoder(ctx context.Context, input io.Reader, config audio.DecodeConfig, identifier string, enhanced bool) (audio.DecodeBackend, error) {
	return pcm.OpenPCM(ctx, input, config, identifier, func(ctx context.Context, r io.Reader) (*Decoder, error) {
		return Open(ctx, r, enhanced)
	}, nil, nil)
}

// PCMFormat returns the native PCM format.
func (d *Decoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

// Close leaves the stream open for the caller.
func (d *Decoder) Close() error { return nil }

// BufferedInput reports bytes pending in the frame and input buffers.
func (d *Decoder) BufferedInput() int { return d.input.Buffered() + d.primedBytes }

// NextBlock decodes the next syncframe.
func (d *Decoder) NextBlock() (audio.Buffer[float32], error) {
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
	packet, err := d.readPacket()
	if err != nil {
		d.failed = codecError(err)
		return nil, d.failed
	}
	block, err := d.decoder.Decode(packet)
	d.failed = codecError(err)
	return block, d.failed
}

func (d *Decoder) readPacket() ([]byte, error) {
	if d.lookaheadErr != nil {
		return nil, d.lookaheadErr
	}
	packet, err := header.ReadSyncframe(d.input, d.packet[:header.MaxSyncframeSize])
	if err != nil || !d.enhanced || !header.IsEnhanced(packet) || header.IsDependent(packet) {
		return packet, err
	}
	// A dependent syncframe belongs to the preceding independent substream.
	// Leave other prefixes buffered for the next read.
	next, err := d.input.Peek(header.PrefixSize)
	if err != nil && !errors.Is(err, io.EOF) {
		d.lookaheadErr = err
	}
	if !header.IsDependent(next) {
		return packet, nil
	}
	dependent, err := header.ReadSyncframe(d.input, d.packet[len(packet):])
	if err != nil {
		return nil, err
	}
	return d.packet[:len(packet)+len(dependent)], nil
}

func codecError(err error) error {
	if errors.Is(err, header.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}
