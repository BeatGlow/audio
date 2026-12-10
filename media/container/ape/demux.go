package ape

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"

	apecore "github.com/BeatGlow/audio/internal/ape"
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
	frames, stream, err := describe(ctx, file)
	if err != nil {
		return nil, err
	}
	h := frames.Header()
	d := &demuxer{
		ctx:    ctx,
		frames: frames,
		h:      h,
		limit:  o.PacketLimit,
		total:  stream.Frames,
	}
	d.meta = readTags(file, o.Metadata)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.streams = []media.Stream{stream}
	return d, nil
}

// describe parses the header of file and describes its stream.
func describe(ctx context.Context, file *io.SectionReader) (*apecore.Frames, media.Stream, error) {
	frames, err := apecore.NewFrames(file, file.Size())
	if err != nil {
		return nil, media.Stream{}, errorf("%w", err)
	}
	h := frames.Header()
	config := make([]byte, h.ConfigSize())
	if err := apecore.ReadAt(file, config, 0); err != nil {
		return nil, media.Stream{}, errorf("%w", err)
	}
	stream, match := media.Identify(Name, media.NativeStream{
		ID:      nativeID(h.Version),
		Headers: [][]byte{config},
		Format:  audio.Format{Layout: apecore.PlaybackLayout(h, file)},
	})
	if match != media.Matched {
		return nil, media.Stream{}, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	return frames, stream, nil
}

// forwardWindow bounds the bytes DescribeForward reads.
const forwardWindow = 64 << 10

// DescribeForward implements media.ForwardDescriber. It describes the stream
// from the first bytes of the input, as far as the header and the seek table
// fit in them. Reading its packets fails with media.ErrSeekRequired.
func (Container) DescribeForward(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if o.TrackSelected {
		return nil, errorf("%w", media.ErrTrackSelectionUnsupported)
	}
	buf := make([]byte, forwardWindow)
	n, err := io.ReadFull(in.Reader, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	_, stream, err := describe(ctx, io.NewSectionReader(bytes.NewReader(buf[:n]), 0, int64(n)))
	if err != nil {
		return nil, err
	}
	return describedOnly{streams: []media.Stream{stream}}, nil
}

// describedOnly reports streams and cannot read packets.
type describedOnly struct{ streams []media.Stream }

func (d describedOnly) Streams() []media.Stream { return d.streams }
func (describedOnly) ReadPacket() (media.Packet, error) {
	return media.Packet{}, errorf("%w", media.ErrSeekRequired)
}
func (describedOnly) Close() error { return nil }

// readTags reads the APE and ID3v1 tags. A
// malformed tag does not stop playback and keeps what was read before it.
func readTags(file *io.SectionReader, mode media.MetadataMode) tag.Metadata {
	if mode == media.MetadataNone {
		return tag.Metadata{}
	}
	result, _ := apecore.ReadTags(file, file.Size())
	if mode == media.MetadataTextOnly {
		result = tagdata.Result{Texts: result.Texts}
	}
	return result.Metadata()
}

type demuxer struct {
	ctx     context.Context
	frames  *apecore.Frames
	h       apecore.Header
	streams []media.Stream
	meta    tag.Metadata
	limit   int
	total   int64 // Sample frames in the file.

	next   int64 // The next frame to read.
	read   int
	buf    []byte
	closed bool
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

// StreamLength returns the length of the stream in samples, which the header
// gives exactly.
func (d *demuxer) StreamLength(stream int) (int64, bool) {
	if stream != 0 {
		return 0, false
	}
	return d.total, true
}

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// ReadPacket returns the next frame. Its data is borrowed until the next
// call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.next >= d.h.Frames {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	// The first byte carries the position of the frame's first bit.
	data, info, err := d.frames.AppendFrame(append(d.buf[:0], 0), d.next)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return media.Packet{}, errorf("frame %d: %w", d.next, err)
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	d.buf = data
	data[0] = byte(info.Bit)
	p := media.Packet{
		Data:     data,
		PTS:      d.next * d.h.FrameBlocks,
		Duration: info.Blocks,
		End:      media.NoTime,
		Sync:     true,
		Offset:   info.Start,
	}
	d.next++
	d.read++
	return p, nil
}

// SeekPacket lands on the start of the frame that holds pts. A target at or
// after the end lands at the end, where the next ReadPacket returns io.EOF.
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
	if pts >= d.total {
		d.next = d.h.Frames
		return d.total, nil
	}
	d.next = pts / d.h.FrameBlocks
	return d.next * d.h.FrameBlocks, nil
}
