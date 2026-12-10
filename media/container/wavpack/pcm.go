package wavpack

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/BeatGlow/audio/internal/wavpack"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// correctionExtension is the extension of the correction file of a hybrid
// file.
const correctionExtension = ".wvc"

func newPCMDemuxer(ctx context.Context, main io.Reader, random bool, o media.DemuxOptions) (media.Demuxer, error) {
	reader, err := wavpack.NewGroupReader(main)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, errorf("%w", err)
	}
	var closer io.Closer
	// Only a hybrid file has a correction file.
	if open := o.OpenFile; open != nil && o.Name != "" && reader.Info().Hybrid {
		name := strings.TrimSuffix(o.Name, path.Ext(o.Name)) + correctionExtension
		rs, err := open(name)
		switch {
		case err == nil:
			reader.SetCorrection(rs)
			closer, _ = rs.(io.Closer)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, errorf("open %s: %w", name, err)
		}
	}
	info := reader.Info()
	stream, match := media.Identify(Name, media.NativeStream{ID: nativePCMID, Format: info.Format()})
	if match != media.Matched {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	stream.Config = reader.Config()
	stream.Format = info.Format()
	stream.Frames = media.NoTime
	if info.Total >= 0 {
		stream.Frames = info.Total
	}
	d := &pcmDemuxer{ctx: ctx, reader: reader, streams: []media.Stream{stream}, limit: o.PacketLimit, closer: closer}
	if random && reader.Seekable() {
		return &seekPCMDemuxer{d}, nil
	}
	return d, nil
}

type pcmDemuxer struct {
	ctx     context.Context
	reader  *wavpack.GroupReader
	streams []media.Stream
	limit   int
	read    int
	closer  io.Closer
	closed  bool
}

var _ media.MetadataSource = (*pcmDemuxer)(nil)

func (d *pcmDemuxer) Streams() []media.Stream { return d.streams }

// Metadata reports no tags.
func (d *pcmDemuxer) Metadata() tag.Metadata { return tag.Metadata{} }

// TakeMetadataUpdates reports no in-band changes.
func (d *pcmDemuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *pcmDemuxer) Close() error {
	if d.closed {
		return nil
	}
	d.closed = true
	if d.closer != nil {
		return d.closer.Close()
	}
	return nil
}

func (d *pcmDemuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	group, err := d.reader.Next()
	if err != nil {
		if err == io.EOF {
			return media.Packet{}, io.EOF
		}
		return media.Packet{}, errorf("%w", err)
	}
	d.read++
	return media.Packet{
		Data: group.Data, PTS: group.Start, Duration: int64(group.Frames),
		End: media.NoTime, Sync: true, Offset: -1,
	}, nil
}

// seekPCMDemuxer adds seeking, for input that allows random access.
type seekPCMDemuxer struct{ *pcmDemuxer }

// SeekPacket lands on the start of the group that holds pts.
func (d *seekPCMDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if stream != 0 {
		return 0, errorf("%w: stream %d", media.ErrUnsupported, stream)
	}
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	landed, err := d.reader.SeekFrame(max(pts, 0))
	if err != nil {
		return 0, errorf("%w", err)
	}
	return landed, nil
}
