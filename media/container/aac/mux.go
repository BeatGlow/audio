package aac

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
)

// NewMuxer implements media.MuxContainer. Any destination works, because
// ADTS stores no totals.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if w == nil {
		return nil, errorf("nil destination")
	}
	return &muxer{ctx: ctx, w: w, opts: o}, nil
}

type muxer struct {
	ctx   context.Context
	w     io.Writer
	opts  media.MuxOptions
	hdr   mpeg4audio.ADTSHeader
	buf   []byte
	added bool
	done  bool
}

// AddStream describes the single AAC-LC stream and writes the leading ID3
// tag, if the metadata has anything to store.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.done {
		return 0, errorf("%w", io.ErrClosedPipe)
	}
	if m.added {
		return 0, errorf("%w: ADTS holds one stream", media.ErrUnsupported)
	}
	if !(Container{}).Accepts(s.Codec) {
		return 0, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	h, err := headerFor(s)
	if err != nil {
		return 0, err
	}
	tags, err := tagdata.EncodeID3(m.ctx, m.opts.Metadata, m.opts.Strict)
	if errors.Is(err, tagdata.ErrUnsupportedID3) {
		err = fmt.Errorf("%w: %w", media.ErrUnsupportedOption, err)
	}
	if err != nil {
		return 0, errorf("%w", err)
	}
	if len(tags) > 0 {
		if err := writeAll(m.w, tags); err != nil {
			return 0, errorf("%w", err)
		}
	}
	m.hdr, m.added = h, true
	return 0, nil
}

// WritePacket writes a frame header and the access unit.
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
	h := m.hdr
	h.FrameLength = mpeg4audio.ADTSHeaderSize + len(p.Data)
	head, err := mpeg4audio.BuildADTS(h)
	if err != nil {
		return errorf("%w: access unit of %d bytes", err, len(p.Data))
	}
	m.buf = append(append(m.buf[:0], head...), p.Data...)
	if err := writeAll(m.w, m.buf); err != nil {
		return errorf("%w", err)
	}
	return nil
}

// Finish completes the stream. ADTS has no trailer.
func (m *muxer) Finish([]media.Stream) error {
	if m.done || !m.added {
		return errorf("%w", io.ErrClosedPipe)
	}
	m.done = true
	return nil
}

// Abort releases the muxer. Nothing more is written.
func (m *muxer) Abort() error {
	m.done = true
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}
