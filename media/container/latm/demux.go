package latm

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	// frameLimit bounds the access units read.
	frameLimit = 1 << 20

	// configLimit bounds the bytes read while looking for the first
	// StreamMuxConfig.
	configLimit = 1 << 20

	chunkSize = 4096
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
	d := &demuxer{ctx: ctx, r: in.Reader, dec: NewDecoder(), limit: o.PacketLimit}
	// Read until the first StreamMuxConfig, keeping the access units that
	// come before it is known.
	for read := 0; d.dec.Config() == nil; {
		if read >= configLimit {
			return nil, errorf("%w: no StreamMuxConfig in %d bytes", media.ErrCorrupt, read)
		}
		n, err := d.fill()
		read += n
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, errorf("%w", err)
		}
		for {
			au, err := d.dec.Next()
			if err != nil {
				return nil, errorf("%w", err)
			}
			if au == nil {
				break
			}
			d.queue = append(d.queue, au)
		}
	}
	d.dec.ConfigChanged()
	asc, err := mpeg4audio.ParseASC(d.dec.Config())
	if err != nil {
		return nil, errorf("%w: %w", media.ErrUnsupported, err)
	}
	d.frame = samplesPerFrame
	if asc.FrameLengthFlag {
		d.frame = samplesPerShortFrame
	}
	native := media.NativeStream{ID: nativeID, Headers: [][]byte{d.dec.Config()}}
	stream, match := media.Identify(Name, native)
	if match != media.Matched {
		return nil, errorf("%w: no mapping for %s", media.ErrUnsupported, CodecAAC)
	}
	d.streams = []media.Stream{stream}
	return d, nil
}

const (
	samplesPerFrame      = 1024
	samplesPerShortFrame = 960
)

type demuxer struct {
	ctx      context.Context
	r        io.Reader
	dec      *Decoder
	streams  []media.Stream
	queue    [][]byte // Access units found but not yet returned.
	limit    int
	frame    int64 // Samples to an access unit.
	frames   int
	eof      bool
	terminal error
	closed   bool
	chunk    [chunkSize]byte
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

// fill reads one chunk into the decoder and returns its size. It returns
// io.EOF at the end of the input.
func (d *demuxer) fill() (int, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	for {
		n, err := d.r.Read(d.chunk[:])
		d.dec.Feed(d.chunk[:n])
		if n > 0 {
			return n, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// ReadPacket returns the next access unit.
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
	for {
		if err := d.ctx.Err(); err != nil {
			return media.Packet{}, err
		}
		if len(d.queue) == 0 {
			au, err := d.dec.Next()
			if err != nil {
				return media.Packet{}, errorf("%w", err)
			}
			if d.dec.ConfigChanged() {
				return media.Packet{}, errorf("audio format changed")
			}
			if au != nil {
				d.queue = append(d.queue, au)
			}
		}
		if len(d.queue) > 0 {
			break
		}
		if d.eof {
			if d.dec.buffered() >= headerSize {
				return media.Packet{}, errorf("%w: frame cut short", io.ErrUnexpectedEOF)
			}
			return media.Packet{}, io.EOF
		}
		if _, err := d.fill(); err != nil {
			if !errors.Is(err, io.EOF) {
				return media.Packet{}, errorf("%w", err)
			}
			d.eof = true
		}
	}
	if d.frames == frameLimit || d.limit > 0 && d.frames >= d.limit {
		return media.Packet{}, errorf("%w", media.ErrPacketLimit)
	}
	au := d.queue[0]
	d.queue = d.queue[1:]
	p := media.Packet{
		Data:     au,
		PTS:      int64(d.frames) * d.frame,
		Duration: d.frame,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	d.frames++
	return p, nil
}
