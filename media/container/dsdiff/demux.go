package dsdiff

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	packetBytes   = dsd.DSFBlockBytes // Bytes per channel in an uncompressed packet.
	maxDSTFrame   = 65536
	dstFrameTicks = dsd.DSTFrameBytes * 8
)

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
	random := in.RandomAccess()
	if random {
		file, size = in.At, in.Size
	} else {
		file = dsd.NewForwardReaderAt(in.Reader, 0)
	}
	info, err := dsd.Read(file, size, dsd.DSDIFFFormat)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return nil, errorf("%w", err)
	}
	if info.Samples > math.MaxInt64 {
		return nil, errorf("%w: sample count overflows", media.ErrUnsupported)
	}
	id, codec := nativeDSD, CodecDSD
	if info.Compressed {
		id, codec = nativeDST, CodecDST
	}
	stream, match := media.Identify(Name, media.NativeStream{
		ID: id, Format: audio.Format{RateHz: info.Rate, Layout: dsd.DFFLayout(info.DFFChannelIDs)},
	})
	if match != media.Matched || stream.Codec != codec {
		return nil, errorf("%w: the header does not describe a stream", media.ErrUnsupported)
	}
	stream.Frames = int64(info.Samples)
	stream.DSD.SampleCount = int64(info.Samples)
	d := &demuxer{
		ctx: ctx, file: file, info: info, streams: []media.Stream{stream}, limit: o.PacketLimit,
		channels: info.Channels, pos: info.Data,
	}
	if info.Compressed {
		d.frames = int64(info.Samples) / dstFrameTicks
		d.buf = make([]byte, maxDSTFrame)
		d.offsets = []int64{info.Data}
	} else {
		d.buf = make([]byte, packetBytes*info.Channels)
		d.total = int64(info.Samples) / 8
	}
	if random && o.Metadata != media.MetadataNone {
		result, _ := dsd.ReadTags(file, size, dsd.DSDIFFFormat)
		if o.Metadata == media.MetadataTextOnly {
			result = tagdata.Result{Texts: result.Texts}
		}
		d.meta = result.Metadata()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if random {
		return &seekDemuxer{d}, nil
	}
	return d, nil
}

type demuxer struct {
	ctx      context.Context
	file     io.ReaderAt
	info     dsd.Info
	streams  []media.Stream
	meta     tag.Metadata
	limit    int
	read     int
	channels int
	buf      []byte
	closed   bool

	// Uncompressed audio.
	total int64 // Bytes per channel.
	done  int64 // Bytes per channel delivered.

	// DST: the offsets of the chunks after each frame seen so far, and the
	// number of frames the stream declares.
	frames  int64
	frame   int64
	offsets []int64 // offsets[i] is where the search for frame i starts.
	pos     int64   // Offset of the next unread byte or chunk.
}

var (
	_ media.MetadataSource = (*demuxer)(nil)
	_ media.PacketSeeker   = (*seekDemuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

// Metadata returns the ID3 chunk's tags.
func (d *demuxer) Metadata() tag.Metadata { return d.meta }

// TakeMetadataUpdates reports no in-band changes.
func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error { d.closed = true; return nil }

func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.info.Compressed {
		return d.readFrame()
	}
	if d.done >= d.total {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	n := min(int64(packetBytes), d.total-d.done)
	data := d.buf[:n*int64(d.channels)]
	offset := d.info.Data + d.done*int64(d.channels)
	if _, err := d.file.ReadAt(data, offset); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return media.Packet{}, errorf("sound data at %d: %w", offset, err)
	}
	p := media.Packet{Data: data, PTS: d.done * 8, Duration: n * 8, End: media.NoTime, Sync: true, Offset: offset}
	d.done += n
	d.read++
	return p, nil
}

// readFrame returns the next DSTF chunk, skipping other chunks.
func (d *demuxer) readFrame() (media.Packet, error) {
	if d.frame >= d.frames {
		return media.Packet{}, io.EOF
	}
	if d.limit > 0 && d.read >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	for {
		if d.pos == d.info.DSTEnd {
			return media.Packet{}, errorf("DST frame %d: %w", d.frame, io.ErrUnexpectedEOF)
		}
		chunk, err := dsd.ReadChunk(d.file, d.pos, d.info.DSTEnd)
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return media.Packet{}, errorf("DST frame %d: %w", d.frame, err)
		}
		if chunk.Name != "DSTF" {
			d.pos = chunk.Next
			continue
		}
		size := chunk.End - chunk.Start
		if size < 1 || size > maxDSTFrame {
			return media.Packet{}, errorf("%w: invalid DST frame size %d", media.ErrUnsupported, size)
		}
		if _, err := d.file.ReadAt(d.buf[:size], chunk.Start); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return media.Packet{}, errorf("DST frame %d: %w", d.frame, err)
		}
		p := media.Packet{
			Data: d.buf[:size], PTS: d.frame * dstFrameTicks, Duration: dstFrameTicks,
			End: media.NoTime, Sync: true, Offset: chunk.Start,
		}
		d.pos = chunk.Next
		d.frame++
		d.read++
		if int64(len(d.offsets)) == d.frame {
			d.offsets = append(d.offsets, d.pos)
		}
		return p, nil
	}
}

// seekDemuxer adds seeking for random-access input.
type seekDemuxer struct{ *demuxer }

// SeekPacket lands on the packet that holds pts: the byte for uncompressed
// audio and the frame start for DST.
func (d *seekDemuxer) SeekPacket(stream int, pts int64) (int64, error) {
	if stream != 0 {
		return 0, errorf("%w: stream %d", audio.ErrInvalidTrack, stream)
	}
	if d.closed {
		return 0, io.ErrClosedPipe
	}
	total := int64(d.info.Samples)
	if pts >= total {
		d.done, d.frame, d.pos = d.total, d.frames, d.info.DSTEnd
		return total, nil
	}
	pts = max(pts, 0)
	if !d.info.Compressed {
		d.done = pts / 8
		return d.done * 8, nil
	}
	target := pts / dstFrameTicks
	// Walk the chunks, which are small to skip, until frame target is next.
	for int64(len(d.offsets)) <= target {
		d.frame, d.pos = int64(len(d.offsets))-1, d.offsets[len(d.offsets)-1]
		if _, err := d.readFrame(); err != nil {
			return 0, err
		}
	}
	d.frame, d.pos = target, d.offsets[target]
	return target * dstFrameTicks, nil
}
