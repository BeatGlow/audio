package wavpack

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/wavpack"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const packetBytes = 4096 // Bytes per channel in a packet.

// newDSDDemuxer reads DSD from r, which is positioned at the first block.
func newDSDDemuxer(ctx context.Context, r io.Reader, o media.DemuxOptions) (media.Demuxer, error) {
	src, err := wavpack.OpenDSD(ctx, r)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, errorf("%w", err)
	}
	format := src.DSDFormat()
	stream, match := media.Identify(Name, media.NativeStream{
		ID: nativeDSDID, Format: audio.Format{RateHz: format.RateHz, Layout: format.Layout},
	})
	if match != media.Matched {
		return nil, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	stream.Frames = format.SampleCount
	stream.DSD.SampleCount = format.SampleCount
	channels := len(format.Layout)
	return &dsdDemuxer{
		ctx: ctx, src: src, streams: []media.Stream{stream}, limit: o.PacketLimit,
		channels: channels, left: (format.SampleCount + 7) / 8, buf: make([]byte, packetBytes*channels),
		samples: format.SampleCount,
	}, nil
}

type dsdDemuxer struct {
	ctx      context.Context
	src      media.DSDSource
	streams  []media.Stream
	limit    int
	read     int
	channels int
	left     int64 // Bytes per channel still to read.
	samples  int64
	pos      int64 // One-bit samples delivered.
	buf      []byte
	closed   bool
}

var _ media.MetadataSource = (*dsdDemuxer)(nil)

func (d *dsdDemuxer) Streams() []media.Stream { return d.streams }

// Metadata reports no tags.
func (d *dsdDemuxer) Metadata() tag.Metadata { return tag.Metadata{} }

// TakeMetadataUpdates reports no in-band changes.
func (d *dsdDemuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *dsdDemuxer) Close() error {
	if d.closed {
		return nil
	}
	d.closed = true
	return d.src.Close()
}

func (d *dsdDemuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.left == 0 {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	n := min(int64(packetBytes), d.left)
	data := d.buf[:n*int64(d.channels)]
	if _, err := io.ReadFull(d.src, data); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return media.Packet{}, errorf("%w", err)
	}
	duration := min(n*8, d.samples-d.pos)
	p := media.Packet{Data: data, PTS: d.pos, Duration: duration, End: media.NoTime, Sync: true, Offset: -1}
	d.pos += duration
	d.left -= n
	d.read++
	return p, nil
}
