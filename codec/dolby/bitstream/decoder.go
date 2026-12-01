// Package bitstream reads standalone AC-3 and E-AC-3 streams.
package bitstream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// PrefixSize is the size of the AC-3 and E-AC-3 syncframe prefix.
const PrefixSize = 6

// E-AC-3 has an 11-bit count of 16-bit words minus one.
const maxDolbySyncframe = 4096

// MatchPrefix identifies the requested standalone Dolby Digital stream type.
func MatchPrefix(prefix []byte, enhanced bool) bool {
	return len(prefix) >= PrefixSize && prefix[0] == 0x0b && prefix[1] == 0x77 &&
		dolby.IsEnhanced(prefix) == enhanced
}

// SampleRate reads the first syncframe and returns its encoded sample rate.
func SampleRate(input io.Reader) int {
	var storage [maxDolbySyncframe]byte
	unit, err := readSyncframe(input, storage[:])
	if err != nil {
		return 0
	}
	rate, _ := dolby.SyncframeRate(unit)
	return rate
}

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
	size := maxDolbySyncframe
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
	return tagdata.OpenPCM(ctx, input, config, identifier, func(ctx context.Context, r io.Reader) (*Decoder, error) {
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
	packet, err := readSyncframe(d.input, d.packet[:maxDolbySyncframe])
	if err != nil || !d.enhanced || !dolby.IsEnhanced(packet) || dolby.IsDependent(packet) {
		return packet, err
	}
	// A dependent syncframe belongs to the preceding independent substream.
	// Leave other prefixes buffered for the next read.
	next, err := d.input.Peek(PrefixSize)
	if err != nil && !errors.Is(err, io.EOF) {
		d.lookaheadErr = err
	}
	if !dolby.IsDependent(next) {
		return packet, nil
	}
	dependent, err := readSyncframe(d.input, d.packet[len(packet):])
	if err != nil {
		return nil, err
	}
	return d.packet[:len(packet)+len(dependent)], nil
}

func readSyncframe(input io.Reader, dst []byte) ([]byte, error) {
	if _, err := io.ReadFull(input, dst[:PrefixSize]); err != nil {
		return nil, err
	}
	size, err := dolby.SyncframeSize(dst[:PrefixSize])
	if err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(input, dst[PrefixSize:size]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return dst[:size], nil
}

func codecError(err error) error {
	if errors.Is(err, dolby.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}
