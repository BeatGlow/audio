// Package alac decodes Apple Lossless audio in progressive MP4 files.
package alac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
)

// MaxPacketSize is the maximum compressed packet size accepted for waveform decoding.
const MaxPacketSize = mp4.MaxPacketSize

// Decoder reads and decodes an ALAC track. Use it for one pass in one goroutine.
type Decoder struct {
	ctx     context.Context
	reader  io.ReadSeeker
	decoder *packetDecoder
	samples []mp4.SampleInfo
	packet  []byte
}

// ErrSeekRequired means the source cannot seek to MP4 metadata and packets.
var ErrSeekRequired = errors.New("ALAC in MP4 requires a seekable reader")

// Open locates the ALAC track and reads its sample table. The caller owns source
// and keeps it open for the duration of Decode. Source must implement
// io.ReadSeeker, since progressive MP4 stores metadata and packets separately.
func Open(ctx context.Context, input io.Reader) (*Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, ok := input.(io.ReadSeeker)
	if !ok {
		return nil, ErrSeekRequired
	}
	reader := contextReader{ctx: ctx, ReadSeeker: source}
	cookie, samples, err := mp4.FindALACTrack(ctx, reader)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoTrack, err)
	}
	config, err := ParseMagicCookie(cookie)
	if err != nil {
		return nil, err
	}
	decoder, err := newPacketDecoder(config)
	if err != nil {
		return nil, err
	}
	return &Decoder{ctx: ctx, reader: reader, decoder: decoder, samples: samples}, nil
}

// Format reports the channel count and native PCM depth.
func (d *Decoder) Format() (channels, bitsPerSample int) {
	config := d.decoder.config
	return int(config.NumChannels), int(config.BitDepth)
}

// Decode delivers one block of signed, right-justified PCM at a time. The
// channel slices are decoder-owned and may only be read during consume.
func (d *Decoder) Decode(consume func([][]int32)) error {
	channels, _ := d.Format()
	var block [maxChannels][]int32
	for idx, sample := range d.samples {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		size := int(sample.Size) // The MP4 reader rejects sizes above MaxPacketSize.
		need := size + alac.Padding
		if cap(d.packet) < need {
			d.packet = make([]byte, need)
		}
		packet := d.packet[:need]
		if _, err := d.reader.Seek(int64(sample.Offset), io.SeekStart); err != nil {
			return fmt.Errorf("seek ALAC packet %d: %w", idx, err)
		}
		if _, err := io.ReadFull(d.reader, packet[:size]); err != nil {
			return fmt.Errorf("read ALAC packet %d: %w", idx, err)
		}
		clear(packet[size:])
		n, err := d.decoder.decode(packet, size)
		if err != nil {
			return fmt.Errorf("decode ALAC packet %d: %w", idx, err)
		}
		if err := d.ctx.Err(); err != nil {
			return err
		}
		for ch := range channels {
			block[ch] = d.decoder.channels[ch][:n:n]
		}
		consume(block[:channels:channels])
	}
	return d.ctx.Err()
}

type contextReader struct {
	ctx context.Context
	io.ReadSeeker
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.ReadSeeker.Read(p)
}
