package ac3

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// maxPacketSyncframes bounds the syncframes one packet holds. The decoder
// refuses packets with more.
const maxPacketSyncframes = 64

// NewDemuxer implements media.DemuxContainer. It reads the first packet to
// learn the codec and the channel layout, and checks its CRC words.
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
	br := bufio.NewReaderSize(in.Reader, 2*dolby.MaxSyncframeSize)
	prefix, err := br.Peek(dolby.PrefixSize)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, errorf("%w", err)
	}
	d := &demuxer{
		ctx:      ctx,
		r:        br,
		enhanced: dolby.IsEnhanced(prefix),
		limit:    o.PacketLimit,
	}
	first, err := d.read()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	native := nativeAC3
	if d.enhanced {
		native = nativeEAC3
	}
	stream, match := media.Identify(Name, media.NativeStream{
		ID:      native,
		Headers: [][]byte{append([]byte(nil), first.Data...)},
	})
	if match != media.Matched {
		// Report why the decoder cannot take the stream.
		_, err := packetFormat(first.Data, d.enhanced)
		if err == nil {
			err = media.ErrUnsupported
		}
		return nil, errorf("%w", err)
	}
	for rest := first.Data; len(rest) != 0; {
		h, frame, err := dolby.ParseSyncframe(rest, d.enhanced)
		if err == nil {
			err = dolby.CheckCRC(frame, h.Enhanced)
		}
		if err != nil {
			return nil, errorf("%w", err)
		}
		rest = rest[h.Size:]
	}
	d.streams = []media.Stream{stream}
	d.queued = &first
	return d, nil
}

type demuxer struct {
	ctx      context.Context
	r        *bufio.Reader
	streams  []media.Stream
	enhanced bool
	limit    int
	packets  int
	pts, pos int64
	queued   *media.Packet
	lookErr  error // A failed look-ahead, reported after the packet it followed.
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

// ReadPacket returns the next packet. Its data is borrowed until the next
// call.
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

// read reads one packet: a syncframe, and for E-AC-3 the dependent
// syncframes that follow an independent one.
func (d *demuxer) read() (media.Packet, error) {
	if err := d.ctx.Err(); err != nil {
		return media.Packet{}, err
	}
	if d.lookErr != nil {
		return media.Packet{}, d.lookErr
	}
	if d.limit > 0 && d.packets >= d.limit {
		if _, err := d.r.Peek(1); errors.Is(err, io.EOF) {
			return media.Packet{}, io.EOF
		}
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	d.buf = d.buf[:0]
	frame, err := d.frame()
	if err != nil {
		return media.Packet{}, err
	}
	h, _, err := dolby.ParseSyncframe(frame, d.enhanced)
	if err != nil {
		return media.Packet{}, errorf("%w", err)
	}
	if d.enhanced && dolby.IsEnhanced(frame) && !dolby.IsDependent(frame) {
		for count := 1; count < maxPacketSyncframes; count++ {
			next, err := d.r.Peek(dolby.PrefixSize)
			if err != nil && !errors.Is(err, io.EOF) {
				d.lookErr = errorf("%w", err)
			}
			if !dolby.IsDependent(next) {
				break
			}
			if _, err := d.frame(); err != nil {
				if err == io.EOF {
					err = errorf("%w", io.ErrUnexpectedEOF)
				}
				return media.Packet{}, err
			}
		}
	}
	duration := int64(h.Blocks * dolby.BlockLength)
	p := media.Packet{
		Data:     d.buf[:len(d.buf):len(d.buf)],
		PTS:      d.pts,
		Duration: duration,
		End:      media.NoTime,
		Sync:     true,
		Offset:   d.pos,
	}
	d.pts += duration
	d.pos += int64(len(d.buf))
	d.packets++
	return p, nil
}

// frame appends the next syncframe to the packet buffer.
func (d *demuxer) frame() ([]byte, error) {
	start := len(d.buf)
	if cap(d.buf)-start < dolby.MaxSyncframeSize {
		grown := make([]byte, start, max(2*cap(d.buf), start+dolby.MaxSyncframeSize))
		copy(grown, d.buf)
		d.buf = grown
	}
	frame, err := dolby.ReadSyncframe(d.r, d.buf[start:start+dolby.MaxSyncframeSize])
	if err != nil {
		if err == io.EOF {
			return nil, io.EOF
		}
		if ctxErr := d.ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, errorf("%w", err)
	}
	d.buf = d.buf[:start+len(frame)]
	return d.buf[start:], nil
}
