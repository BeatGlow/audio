package dsf

import (
	"context"
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/media"
)

// NewMuxer implements media.MuxContainer. Without a declared frame count the
// header is rewritten at the end, so the destination must seek; otherwise
// NewMuxer fails with media.ErrSeekRequired.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	m := &muxer{ctx: ctx, w: w, opts: o}
	if seeker, ok := w.(io.WriteSeeker); ok {
		origin, err := seeker.Seek(0, io.SeekCurrent)
		if err == nil {
			m.seeker, m.origin = seeker, origin
		} else if !o.FramesKnown {
			return nil, errorf("%w: %w", media.ErrSeekRequired, err)
		}
	}
	if !o.FramesKnown && m.seeker == nil {
		return nil, errorf("%w", media.ErrSeekRequired)
	}
	return m, nil
}

// muxer writes one DSD stream.
type muxer struct {
	ctx    context.Context
	w      io.Writer
	opts   media.MuxOptions
	seeker io.WriteSeeker
	origin int64

	added   bool
	done    bool
	known   bool // The header carries the final count.
	format  media.DSDFormat
	kind    uint32
	ch      int
	planes  []byte // One block per channel.
	fill    int    // Bytes per channel in planes.
	blocks  uint64 // Blocks written.
	written int64  // One-bit samples per channel.
}

func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.done {
		return 0, errorf("%w", io.ErrClosedPipe)
	}
	if m.added {
		return 0, errorf("%w: DSF holds one stream", media.ErrUnsupported)
	}
	if s.Codec != CodecDSD || s.DSD == nil {
		return 0, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	native, _, err := mapping{}.Describe(s)
	if err != nil {
		return 0, err
	}
	if !dsd.SupportedRate(uint32(native.Format.RateHz)) {
		return 0, errorf("%w: DSD rate %d", audio.ErrFormat, native.Format.RateHz)
	}
	if m.opts.Strict && (len(m.opts.Metadata.SourceTags()) > 0 || len(m.opts.Metadata.Artwork()) > 0) {
		return 0, errorf("%w: DSF metadata is not supported", media.ErrUnsupportedOption)
	}
	m.known = s.Frames != media.NoTime
	if !m.known && m.seeker == nil {
		return 0, errorf("%w", media.ErrSeekRequired)
	}
	m.format = *s.DSD
	if m.known {
		m.format.SampleCount = s.Frames
	}
	m.kind = channelType(s.DSD.Layout)
	m.ch = len(s.DSD.Layout)
	m.planes = make([]byte, blockBytes*m.ch)
	var samples uint64
	if m.known {
		samples = uint64(s.Frames)
	}
	if err := m.writeHeader(samples); err != nil {
		return 0, err
	}
	m.added = true
	return 0, nil
}

// header builds the 92-byte file and format header.
func (m *muxer) header(samples, blocks uint64) []byte {
	var h [92]byte
	le := binary.LittleEndian
	group := uint64(m.ch * blockBytes)
	copy(h[:4], dsd.DSFSignature)
	le.PutUint64(h[4:], 28)
	le.PutUint64(h[12:], 92+blocks*group)
	copy(h[28:32], "fmt ")
	le.PutUint64(h[32:], 52)
	le.PutUint32(h[40:], 1)
	le.PutUint32(h[48:], m.kind)
	le.PutUint32(h[52:], uint32(m.ch))
	le.PutUint32(h[56:], uint32(m.format.RateHz))
	le.PutUint32(h[60:], 1) // Least significant bit first.
	le.PutUint64(h[64:], samples)
	le.PutUint32(h[72:], blockBytes)
	copy(h[80:84], "data")
	le.PutUint64(h[84:], 12+blocks*group)
	return h[:]
}

func (m *muxer) writeHeader(samples uint64) error {
	blocks := dsd.CeilDiv(samples, blockBytes*8)
	return writeAll(m.w, m.header(samples, blocks))
}

func (m *muxer) WritePacket(p media.Packet) error {
	if m.done || !m.added {
		return errorf("%w", io.ErrClosedPipe)
	}
	if p.Stream != 0 {
		return errorf("%w: stream %d", media.ErrUnsupported, p.Stream)
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	ch := m.ch
	if len(p.Data)%ch != 0 {
		return errorf("%w: DSD packet is not a whole number of channel groups", audio.ErrFormat)
	}
	data := p.Data
	for len(data) > 0 {
		n := min(len(data)/ch, blockBytes-m.fill)
		for c := range ch {
			plane := m.planes[c*blockBytes+m.fill : c*blockBytes+m.fill+n]
			for i := range plane {
				plane[i] = reversed[data[i*ch+c]]
			}
		}
		data = data[n*ch:]
		m.fill += n
		if m.fill == blockBytes {
			if err := m.flushBlock(); err != nil {
				return err
			}
		}
	}
	m.written += p.Duration
	return nil
}

func (m *muxer) flushBlock() error {
	err := writeAll(m.w, m.planes)
	m.fill = 0
	m.blocks++
	return err
}

// Finish pads the last block and, when the count was not declared, rewrites
// the header with the final sizes.
func (m *muxer) Finish(final []media.Stream) error {
	if m.done || !m.added {
		return errorf("%w", io.ErrClosedPipe)
	}
	m.done = true
	if m.known && m.written != m.format.SampleCount {
		return errorf("%w: wrote %d of %d one-bit samples", media.ErrFrameCount, m.written, m.format.SampleCount)
	}
	if len(final) > 0 && final[0].Frames != media.NoTime && final[0].Frames != m.written {
		return errorf("%w: wrote %d of %d one-bit samples", media.ErrFrameCount, m.written, final[0].Frames)
	}
	if m.fill > 0 {
		for c := range m.ch {
			plane := m.planes[c*blockBytes+m.fill : (c+1)*blockBytes]
			for i := range plane {
				plane[i] = 0x96
			}
		}
		if err := m.flushBlock(); err != nil {
			return errorf("%w", err)
		}
	}
	if m.known {
		return nil
	}
	end := m.origin + 92 + int64(m.blocks)*int64(m.ch*blockBytes)
	if _, err := m.seeker.Seek(m.origin, io.SeekStart); err != nil {
		return errorf("%w", err)
	}
	if err := writeAll(m.w, m.header(uint64(m.written), m.blocks)); err != nil {
		return errorf("%w", err)
	}
	if _, err := m.seeker.Seek(end, io.SeekStart); err != nil {
		return errorf("%w", err)
	}
	return nil
}

// Abort releases the muxer. Nothing more is written.
func (m *muxer) Abort() error { m.done = true; return nil }

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}
