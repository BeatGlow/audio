package flac

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/flacmeta"
	"github.com/BeatGlow/audio/media"
)

// NewMuxer implements media.MuxContainer. A destination that seeks gets the
// final STREAMINFO at Finish. Other destinations keep the STREAMINFO written
// first, which has the declared length and no checksum.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	m := &muxer{ctx: ctx, w: w, opts: o}
	if seeker, ok := w.(io.WriteSeeker); ok {
		// Pipes expose Seek through os.File but require forward-only output.
		if origin, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			if origin < 0 || origin > math.MaxInt64-streamInfoOffset-streamInfoSize {
				return nil, fmt.Errorf("flac: %w: invalid FLAC stream offset %d", media.ErrSeekRequired, origin)
			}
			m.seeker, m.origin = seeker, origin
		}
	}
	return m, nil
}

type muxer struct {
	ctx      context.Context
	w        io.Writer
	seeker   io.WriteSeeker
	origin   int64
	opts     media.MuxOptions
	added    bool
	finished bool
}

// AddStream writes the signature, STREAMINFO and the metadata blocks. The
// container holds one stream.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.added {
		return 0, fmt.Errorf("flac: %w: one stream per file", media.ErrUnsupported)
	}
	if err := checkStream(s); err != nil {
		return 0, err
	}
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	blocks, err := flacmeta.Blocks(m.ctx, s.Format.Layout, m.opts.Metadata, m.opts.Strict, false)
	if err != nil {
		return 0, err
	}
	head := make([]byte, 0, streamInfoOffset+streamInfoSize)
	head = append(head, core.Signature...)
	flag := byte(streamInfoMetadata)
	if len(blocks) == 0 {
		flag |= 0x80
	}
	head = append(head, flag, 0, 0, streamInfoSize)
	head = append(head, s.Config...)
	if err := m.write(head); err != nil {
		return 0, err
	}
	for _, block := range blocks {
		if err := m.write(block); err != nil {
			return 0, err
		}
	}
	m.added = true
	return 0, nil
}

// WritePacket writes one frame.
func (m *muxer) WritePacket(p media.Packet) error {
	if !m.added || m.finished {
		return errors.New("flac: no open stream")
	}
	if p.Stream != 0 {
		return fmt.Errorf("flac: no stream %d", p.Stream)
	}
	return m.write(p.Data)
}

// Finish writes the final STREAMINFO over the first one when the destination
// seeks, and leaves the destination at the end of the file.
func (m *muxer) Finish(final []media.Stream) error {
	if !m.added || m.finished {
		return errors.New("flac: no open stream")
	}
	m.finished = true
	if m.seeker == nil {
		return nil
	}
	if len(final) != 1 || len(final[0].Config) != core.StreamInfoSize {
		return fmt.Errorf("flac: %w: Finish needs the final stream with its STREAMINFO", media.ErrUnsupported)
	}
	end, err := m.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if err := m.seek(m.origin + streamInfoOffset); err != nil {
		return err
	}
	return errors.Join(m.write(final[0].Config), m.seek(end))
}

// Abort leaves the file as written so far.
func (m *muxer) Abort() error {
	m.finished = true
	return nil
}

func (m *muxer) write(data []byte) error {
	n, err := m.w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}

func (m *muxer) seek(offset int64) error {
	got, err := m.seeker.Seek(offset, io.SeekStart)
	if err == nil && got != offset {
		err = fmt.Errorf("flac: seek to offset %d reached %d", offset, got)
	}
	return err
}
