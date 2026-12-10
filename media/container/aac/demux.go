package aac

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	// frameLimit bounds the frames read.
	frameLimit = 1 << 20

	samplesPerFrame = 1024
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
	if in.Reader == nil {
		return nil, errorf("nil input")
	}
	br := bufio.NewReaderSize(in.Reader, mpeg4audio.ADTSMaxFrameLength+1)
	prefix, err := br.Peek(mpeg4audio.ADTSHeaderSize)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, errorf("%w", err)
	}
	first, err := mpeg4audio.ParseADTS(prefix)
	if err != nil {
		return nil, errorf("%w", err)
	}
	if err := supported(first); err != nil {
		return nil, err
	}
	native := media.NativeStream{ID: nativeID, Headers: [][]byte{append([]byte(nil), prefix...)}}
	stream, match := media.Identify(Name, native)
	if match != media.Matched {
		return nil, errorf("%w: no mapping for %s", media.ErrUnsupported, CodecAAC)
	}
	return &demuxer{
		ctx:     ctx,
		r:       br,
		streams: []media.Stream{stream},
		first:   first,
		limit:   o.PacketLimit,
	}, nil
}

type demuxer struct {
	ctx      context.Context
	r        *bufio.Reader
	streams  []media.Stream
	first    mpeg4audio.ADTSHeader
	limit    int
	frames   int
	pos      int64 // Bytes of the input delivered.
	terminal error
	closed   bool
	buf      [mpeg4audio.ADTSMaxFrameLength]byte
}

var (
	_ media.Demuxer        = (*demuxer)(nil)
	_ media.MetadataSource = (*demuxer)(nil)
)

func (d *demuxer) Streams() []media.Stream { return d.streams }

func (d *demuxer) Metadata() tag.Metadata { return tag.Metadata{} }

func (d *demuxer) TakeMetadataUpdates() []tag.Update { return nil }

func (d *demuxer) Close() error {
	d.closed = true
	return nil
}

// ReadPacket returns the next frame's access unit.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return media.Packet{}, d.terminal
	}
	p, err := d.read()
	if err != nil {
		d.terminal = err
		return media.Packet{}, err
	}
	return p, nil
}

func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	head := d.buf[:mpeg4audio.ADTSHeaderSize]
	if _, err := io.ReadFull(d.r, head); err != nil {
		if errors.Is(err, io.EOF) && err != io.ErrUnexpectedEOF {
			return media.Packet{}, io.EOF
		}
		return media.Packet{}, errorf("%w", err)
	}
	if d.frames == frameLimit || d.limit > 0 && d.frames >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	h, err := mpeg4audio.ParseADTS(head)
	if err != nil {
		return media.Packet{}, errorf("%w", err)
	}
	if err := supported(h); err != nil {
		return media.Packet{}, err
	}
	if h.SamplingFrequencyIndex != d.first.SamplingFrequencyIndex ||
		h.ChannelConfiguration != d.first.ChannelConfiguration {
		return media.Packet{}, errorf("audio format changed")
	}
	if _, err := io.ReadFull(d.r, d.buf[mpeg4audio.ADTSHeaderSize:h.FrameLength]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		if ctxErr := d.ctx.Err(); ctxErr != nil {
			return media.Packet{}, ctxErr
		}
		return media.Packet{}, errorf("%w", err)
	}
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	p := media.Packet{
		Data:     d.buf[h.PayloadOffset():h.FrameLength:h.FrameLength],
		PTS:      int64(d.frames) * samplesPerFrame,
		Duration: samplesPerFrame,
		End:      media.NoTime,
		Sync:     true,
		Offset:   d.pos,
	}
	d.pos += int64(h.FrameLength)
	d.frames++
	return p, nil
}
