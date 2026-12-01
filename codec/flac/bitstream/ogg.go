// Package bitstream handles FLAC container mappings.
package bitstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	flacheader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// OggDecoder reads decoded audio from a selected Ogg logical stream.
type OggDecoder struct {
	ctx      context.Context
	packets  *ogg.Reader
	tags     tagdata.Result
	terminal error
	*PacketDecoder
	total  uint64
	read   uint64
	layout audio.Layout
	order  []int
	planes [8][]int32
}

// OpenOgg consumes the identification and metadata packets of a selected stream.
func OpenOgg(ctx context.Context, packets *ogg.Reader) (*OggDecoder, error) {
	headers, err := flacheader.ReadOggHeaders(packets)
	if errors.Is(err, flacheader.ErrUnsupported) {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	if err != nil {
		return nil, err
	}
	decoder, err := NewPacketDecoder(headers.Stream.StreamInfo)
	if err != nil {
		return nil, err
	}
	layout, order := flac.ChannelLayoutFromTags(headers.Stream.Channels, headers.Tags)
	return &OggDecoder{
		ctx: ctx, packets: packets, tags: headers.Tags,
		PacketDecoder: decoder, total: headers.Stream.TotalSamples,
		layout: layout, order: order,
	}, nil
}

func (d *OggDecoder) PCMFormat() audio.Format {
	format := d.PacketDecoder.PCMFormat()
	format.Layout = slices.Clone(d.layout)
	return format
}

func (d *OggDecoder) FrameCount() (int64, bool) { return int64(d.total), d.total != 0 }

func (d *OggDecoder) NextBlock() (audio.Buffer[int32], error) {
	if d.terminal != nil {
		return nil, d.terminal
	}
	block, err := d.readBlock()
	if err != nil {
		d.terminal = err
	}
	return block, err
}

func (d *OggDecoder) readBlock() (audio.Buffer[int32], error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	packet, err := d.packets.Next()
	// Some muxers emit a zero-byte EOS packet after the last FLAC frame.
	if err == io.EOF || err == nil && packet.StreamEnd && len(packet.Data) == 0 {
		if d.total != 0 && d.read != d.total {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, io.EOF
	}
	if err != nil {
		return nil, err
	}
	block, err := d.Decode(packet.Data)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	d.read += uint64(block.Frames())
	if d.total != 0 && (d.read > d.total || packet.StreamEnd && d.read != d.total) {
		return nil, io.ErrUnexpectedEOF
	}
	if d.order == nil {
		return block, nil
	}
	for ch, filePlane := range d.order {
		d.planes[ch] = block[filePlane]
	}
	return audio.Buffer[int32](d.planes[:len(d.order)]), nil
}

// MetadataTags returns the tags from the Ogg headers.
func (d *OggDecoder) MetadataTags() tagdata.Result { return d.tags }

// BufferedInput reports bytes remaining in the current Ogg page.
func (d *OggDecoder) BufferedInput() int { return d.packets.Buffered() }

// Close releases playback state. The caller owns the source.
func (d *OggDecoder) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func oggRequired(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
