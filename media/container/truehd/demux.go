package truehd

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// majorSync is the word that starts a major sync, at byte 4 of an access
// unit.
const majorSync = 0xf8726fba

// NewDemuxer implements media.DemuxContainer. It skips a timestamp header,
// reads the first access unit to learn the channel layout, and decodes it.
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
	br := bufio.NewReaderSize(in.Reader, 2*truehd.MaxAccessUnitSize)
	prefix, err := br.Peek(truehd.StreamPrefixSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, errorf("%w", err)
	}
	offset, ok := truehd.StreamOffset(prefix)
	if !ok {
		return nil, errorf("%w: no major sync at the start", media.ErrUnsupported)
	}
	if _, err := br.Discard(offset); err != nil {
		return nil, errorf("%w", err)
	}
	d := &demuxer{
		ctx:   ctx,
		r:     br,
		limit: o.PacketLimit,
		pos:   int64(offset),
		buf:   make([]byte, truehd.MaxAccessUnitSize),
	}
	first, err := d.read()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	stream, match := media.Identify(Name, media.NativeStream{
		ID:      nativeID,
		Headers: [][]byte{append([]byte(nil), first.Data...)},
	})
	if match != media.Matched {
		// Report why the decoder cannot take the stream.
		_, err := accessUnitFormat(first.Data)
		if err == nil {
			err = media.ErrUnsupported
		}
		return nil, errorf("%w", err)
	}
	d.streams = []media.Stream{stream}
	d.queued = &first
	return d, nil
}

type demuxer struct {
	ctx      context.Context
	r        *bufio.Reader
	streams  []media.Stream
	limit    int
	packets  int
	samples  int64 // Samples per access unit, from the latest major sync.
	pts, pos int64
	queued   *media.Packet
	terminal error
	closed   bool
	buf      []byte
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

// ReadPacket returns the next access unit. Its data is borrowed until the
// next call.
func (d *demuxer) ReadPacket() (media.Packet, error) {
	if d.closed {
		return media.Packet{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return media.Packet{}, d.terminal
	}
	if p := d.queued; p != nil {
		d.queued = nil
		return *p, nil
	}
	p, err := d.read()
	if err != nil {
		d.terminal = err
		return media.Packet{}, err
	}
	return p, nil
}

// samplesPerUnit reads the access unit length from a major sync's rate code:
// 40 samples at 48000 and 44100 Hz, doubled for each doubling of the rate. It
// reports false for an access unit without a major sync, and for a rate code
// the decoder refuses, which it reports itself.
func samplesPerUnit(unit []byte) (int64, bool) {
	if len(unit) < 9 || uint32(unit[4])<<24|uint32(unit[5])<<16|uint32(unit[6])<<8|uint32(unit[7]) != majorSync {
		return 0, false
	}
	switch code := unit[8] >> 4; {
	case code <= 2:
		return int64(40) << code, true
	case code >= 8 && code <= 10:
		return int64(40) << (code - 8), true
	}
	return 0, true
}

func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.limit > 0 && d.packets >= d.limit {
		if _, err := d.r.Peek(1); errors.Is(err, io.EOF) {
			return media.Packet{}, io.EOF
		}
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	unit, err := truehd.ReadUnit(d.r, d.buf)
	if err != nil {
		if err == io.EOF {
			return media.Packet{}, io.EOF
		}
		if ctxErr := d.ctx.Err(); ctxErr != nil {
			return media.Packet{}, ctxErr
		}
		return media.Packet{}, errorf("%w", err)
	}
	samples, sync := samplesPerUnit(unit)
	if sync && samples != 0 {
		d.samples = samples
	}
	p := media.Packet{
		Data:     unit[:len(unit):len(unit)],
		PTS:      d.pts,
		Duration: d.samples,
		End:      media.NoTime,
		Sync:     sync,
		Offset:   d.pos,
	}
	d.pts += d.samples
	d.pos += int64(len(unit))
	d.packets++
	return p, nil
}
