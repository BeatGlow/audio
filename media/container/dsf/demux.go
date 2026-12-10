package dsf

import (
	"context"
	"errors"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const blockBytes = dsd.DSFBlockBytes

var reversed = func() (t [256]byte) {
	for i := range t {
		t[i] = bits.Reverse8(byte(i))
	}
	return
}()

// NewDemuxer implements media.DemuxContainer.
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
	var file io.ReaderAt
	var size int64 = math.MaxInt64
	var forward *dsd.ForwardReaderAt
	if in.RandomAccess() {
		file, size = in.At, in.Size
	} else {
		forward = dsd.NewForwardReaderAt(in.Reader, 0)
		file = forward
	}
	info, err := dsd.Read(file, size, dsd.Format)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return nil, errorf("%w", err)
	}
	if info.Samples > math.MaxInt64 {
		return nil, errorf("%w: sample count overflows", media.ErrUnsupported)
	}
	layout := dsd.DSFLayout(info.DSFChannelType)
	stream, match := media.Identify(Name, media.NativeStream{
		ID: nativeID, Format: audio.Format{RateHz: info.Rate, Layout: layout},
	})
	if match != media.Matched {
		return nil, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	stream.Frames = int64(info.Samples)
	stream.DSD.SampleCount = int64(info.Samples)
	d := &demuxer{
		ctx: ctx, info: info, streams: []media.Stream{stream}, limit: o.PacketLimit,
		raw: make([]byte, blockBytes*info.Channels), out: make([]byte, blockBytes*info.Channels),
	}
	if forward != nil {
		d.stream = in.Reader
		return d, nil
	}
	d.file = file
	if o.Metadata != media.MetadataNone {
		result, _ := dsd.ReadTags(file, size, dsd.Format)
		if o.Metadata == media.MetadataTextOnly {
			result = tagdata.Result{Texts: result.Texts}
		}
		d.meta = result.Metadata()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &seekDemuxer{d}, nil
}

type demuxer struct {
	ctx     context.Context
	file    io.ReaderAt // Nil for a forward-only input.
	stream  io.Reader   // Forward-only input at the next block.
	info    dsd.Info
	streams []media.Stream
	meta    tag.Metadata
	limit   int
	read    int
	block   int64
	raw     []byte
	out     []byte
	closed  bool
}

var (
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the trailing ID3 tag.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates reports no in-band changes.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error { d.closed = true; return nil }

// ReadPacket returns the next block group. Its data is borrowed until the
// next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	const perBlock = int64(blockBytes) * 8
	start := d.block * perBlock
	if start >= int64(d.info.Samples) {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	ch := d.info.Channels
	group := blockBytes * ch
	offset := d.info.Data + d.block*int64(group)
	var err error
	if d.file != nil {
		_, err = d.file.ReadAt(d.raw, offset)
	} else {
		_, err = io.ReadFull(d.stream, d.raw)
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return media.Packet{}, errorf("block %d: %w", d.block, err)
	}
	bitsHere := min(perBlock, int64(d.info.Samples)-start)
	n := int((bitsHere + 7) / 8)
	out := d.out[:n*ch]
	for c := range ch {
		plane := d.raw[c*blockBytes : c*blockBytes+n]
		if d.info.LSBFirst {
			for i, b := range plane {
				out[i*ch+c] = reversed[b]
			}
		} else {
			for i, b := range plane {
				out[i*ch+c] = b
			}
		}
	}
	d.block++
	d.read++
	return media.Packet{
		Data: out, PTS: start, Duration: bitsHere, End: media.NoTime, Sync: true, Offset: offset,
	}, nil
}

// seekDemuxer adds seeking for random-access input.
type seekDemuxer struct{ *demuxer }

// SeekPacket lands on the start of the block group that holds pts.
func (d *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if stream != 0 {
		return 0, errorf("%w: stream %d", audio.ErrInvalidTrack, stream)
	}
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	const perBlock = int64(blockBytes) * 8
	total := int64(d.info.Samples)
	if pts >= total {
		d.block = (total + perBlock - 1) / perBlock
		return total, nil
	}
	d.block = max(pts, 0) / perBlock
	return d.block * perBlock, nil
}
