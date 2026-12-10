package ogg

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// NewMuxer implements media.MuxContainer. The destination needs no seeking. A
// page gets the granule of the end of its last packet: [media.Packet.End] when
// set, and otherwise its PTS and Duration less TrimEnd.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	return &muxer{ctx: ctx, w: newPageWriter(w), opts: o}, nil
}

type muxer struct {
	ctx   context.Context
	w     *pageWriter
	opts  media.MuxOptions
	rules muxRules

	added, finished bool
	packets         int
	held            []byte // The packet not yet written, when the mapping keeps the last one apart.
	heldGranule     int64
	hasHeld         bool
}

// AddStream writes the header packets of the stream. The container holds one
// stream, as one link.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.added {
		return 0, fmt.Errorf("ogg: %w: one stream per file", media.ErrUnsupported)
	}
	sm, ok := mappingFor(s.Codec)
	if !ok {
		return 0, fmt.Errorf("ogg: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	md := m.opts.Metadata
	if len(md.SourceTags()) == 0 && len(md.Artwork()) == 0 {
		md = s.Metadata
	}
	headers, err := sm.headers(m.ctx, s, md, m.opts.Strict)
	if err != nil {
		return 0, err
	}
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	m.rules = sm.muxRules()
	for _, h := range headers {
		switch {
		case m.rules.zeroHeaderGranule:
			err = m.w.WriteHeaderPacket(h)
		default:
			err = m.w.WritePacket(h, 0)
		}
		if err != nil {
			return 0, err
		}
	}
	if err := m.w.Flush(); err != nil {
		return 0, err
	}
	m.added = true
	return 0, nil
}

// WritePacket writes one packet with the granule of its end.
func (m *muxer) WritePacket(p media.Packet) error {
	if !m.added || m.finished {
		return errors.New("ogg: no open stream")
	}
	if p.Stream != 0 {
		return fmt.Errorf("ogg: no stream %d", p.Stream)
	}
	granule := p.End
	if granule == media.NoTime {
		if p.PTS == media.NoTime || p.Duration == media.NoTime {
			return fmt.Errorf("ogg: %w: packet has no end time", media.ErrUnsupported)
		}
		granule = p.PTS + p.Duration - p.TrimEnd
	}
	if granule < 0 {
		return fmt.Errorf("ogg: invalid packet end %d", granule)
	}
	m.packets++
	if !m.rules.lastOnOwnPage {
		return m.w.WritePacket(p.Data, granule)
	}
	// The last packet goes on its own page, so keep one back.
	if m.hasHeld {
		if err := m.w.WritePacket(m.held, m.heldGranule); err != nil {
			return err
		}
	}
	m.held = append(m.held[:0], p.Data...)
	m.heldGranule, m.hasHeld = granule, true
	return nil
}

// Finish ends the stream. The final streams have no use here, since the
// headers are written already.
func (m *muxer) Finish([]media.Stream) error {
	if !m.added || m.finished {
		return errors.New("ogg: no open stream")
	}
	m.finished = true
	if m.hasHeld {
		if err := m.w.Flush(); err != nil {
			return err
		}
		if err := m.w.WritePacket(m.held, m.heldGranule); err != nil {
			return err
		}
	}
	if m.packets == 0 && m.rules.emptyEnd {
		// An empty packet ends a stream that has no audio.
		if err := m.w.WritePacket(nil, 0); err != nil {
			return err
		}
	}
	return m.w.Finish()
}

// Abort leaves the output as written so far.
func (m *muxer) Abort() error {
	m.finished = true
	return nil
}
