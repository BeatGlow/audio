package asf

import (
	"context"
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// NewDemuxer implements media.DemuxContainer. It needs random access.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.TrackSelected {
		return nil, errorf("%w", media.ErrTrackSelectionUnsupported)
	}
	if !in.RandomAccess() {
		return nil, errorf("%w", media.ErrSeekRequired)
	}
	file := io.NewSectionReader(in.At, 0, in.Size)
	h, err := readHeader(file, file.Size(), o.Metadata != media.MetadataNone)
	if err != nil {
		return nil, errorf("%w", err)
	}
	if h.StreamNumber == 0 {
		return nil, errorf("%w: no Windows Media Audio stream", media.ErrUnsupported)
	}
	blocks, err := openBlocks(ctx, file, h, point{})
	if err != nil {
		return nil, err
	}
	tagID := binary.LittleEndian.Uint16(h.CodecConfig)
	stream, match := media.Identify(Name, media.NativeStream{
		ID:      nativeID(tagID),
		Headers: [][]byte{h.CodecConfig},
	})
	if match != media.Matched {
		return nil, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	meta := h.Metadata
	if o.Metadata == media.MetadataTextOnly {
		meta = tagdata.Result{Texts: meta.Texts}
	}
	d := &demuxer{
		ctx:     ctx,
		file:    file,
		h:       h,
		streams: []media.Stream{stream},
		meta:    meta.Metadata(),
		limit:   o.PacketLimit,
		blocks:  blocks,
		pts:     0,
	}
	return d, nil
}

type demuxer struct {
	ctx     context.Context
	file    *io.SectionReader
	h       header
	streams []media.Stream
	meta    tag.Metadata
	limit   int

	blocks *blockReader
	pts    int64 // The PTS of the next packet, or NoTime.
	read   int

	idx     *index // Built by the first seek or length request.
	indexed bool
	closed  bool
}

var (
	_ media.PacketSeeker   = (*demuxer)(nil)
	_ media.StreamLengther = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the file-level tags.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates reports no in-band changes.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	d.closed = true
	d.blocks, d.idx = nil, nil
	return nil
}

// ReadPacket returns the next codec block, borrowed until the next call. Its
// PTS is known only for the first block after open or a seek.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	block, err := d.blocks.next()
	if err != nil {
		return media.Packet{}, err
	}
	p := media.Packet{
		Data:     block,
		PTS:      d.pts,
		Duration: media.NoTime,
		End:      media.NoTime,
		Sync:     d.pts != media.NoTime,
		Offset:   d.h.DataOffset() + dataHeader + d.blocks.at.packet,
	}
	d.pts = media.NoTime
	d.read++
	return p, nil
}

// ensureIndex counts the whole stream, once.
func (d *demuxer) ensureIndex() (*index, error) {
	if !d.indexed {
		x, err := newIndex(d.ctx, d)
		if err != nil {
			return nil, err
		}
		d.idx, d.indexed = x, true
	}
	if d.idx != nil {
		if err := d.idx.scan(d.ctx); err != nil {
			return nil, err
		}
	}
	return d.idx, nil
}

// StreamLength returns the length of the stream in samples when the demuxer
// can count it without decoding.
func (d *demuxer) StreamLength(stream int) (int64, bool) {
	if stream != 0 || d.closed {
		return 0, false
	}
	x, err := d.ensureIndex()
	if err != nil || x == nil || !x.exact {
		return 0, false
	}
	return x.total, true
}

// SeekPacket lands on the last checkpoint at or before pts, which is the
// start of the stream for formats a decoder cannot enter midway.
func (d *demuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	if stream != 0 {
		return 0, errorf("no stream %d", stream)
	}
	if pts < 0 {
		return 0, errorf("invalid seek time %d", pts)
	}
	var at point
	if pts > 0 {
		x, err := d.ensureIndex()
		if err != nil {
			return 0, err
		}
		if x != nil {
			at, _ = x.before(pts)
		}
	}
	blocks, err := openBlocks(d.ctx, d.file, d.h, at)
	if err != nil {
		return 0, err
	}
	d.blocks, d.pts = blocks, at.pos
	return at.pos, nil
}
