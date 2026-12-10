package tta

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag/id3"
)

// NewMuxer implements media.MuxContainer. A destination that seeks, with a
// declared frame count, gets the frames as they come and the header and seek
// table at Finish. Any other destination gets the whole file at Finish.
//
// The muxer writes an ID3v2.4 tag when there is metadata, then the header, the
// seek table and the frames. The tags at the end of a file are only read.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	m := &muxer{ctx: ctx, w: w, opts: o}
	if seeker, ok := w.(io.WriteSeeker); ok && o.FramesKnown {
		// Pipes expose Seek through os.File but require forward-only output.
		if origin, err := seeker.Seek(0, io.SeekCurrent); err == nil && origin >= 0 {
			m.seeker, m.origin = seeker, origin
		}
	}
	return m, nil
}

type muxer struct {
	ctx    context.Context
	w      io.Writer
	seeker io.WriteSeeker // Set when the frames stream out.
	origin int64
	opts   media.MuxOptions

	added, finished bool
	h               header
	config          []byte
	tag             []byte
	reserved        int64 // Frames the reserved table holds, when streaming.
	sizes           []uint32
	samples         int64
	pending         bytes.Buffer // The frames, when not streaming.
}

var _ media.Muxer = (*muxer)(nil)

// AddStream implements media.Muxer. The file holds one stream. With a
// streaming destination it writes the tag, a first header and the room for
// the seek table.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.added {
		return 0, errorf("%w: one stream per file", media.ErrUnsupported)
	}
	if s.Codec != CodecTTA {
		return 0, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	if len(s.Config) != headerSize {
		return 0, errorf("%w: the configuration has %d bytes, want %d", audio.ErrFormat, len(s.Config), headerSize)
	}
	h, err := parseHeader(s.Config)
	if err != nil {
		return 0, err
	}
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	tagBytes, err := id3.Encode(m.ctx, m.opts.Metadata, id3.Options{Strict: m.opts.Strict})
	if err != nil {
		return 0, errorf("%w", err)
	}
	if m.opts.FramesKnown && (m.opts.Frames < 0 || m.opts.Frames > math.MaxUint32) {
		return 0, errorf("%w: %d sample frames", media.ErrFrameCount, m.opts.Frames)
	}
	m.h, m.config, m.tag, m.added = h, bytes.Clone(s.Config), tagBytes, true
	if m.seeker == nil {
		return 0, nil
	}
	m.reserved = (m.opts.Frames + h.frameSamples() - 1) / h.frameSamples()
	first := withSamples(m.config, uint32(m.opts.Frames))
	if err := m.write(tagBytes); err != nil {
		return 0, err
	}
	if err := m.write(first); err != nil {
		return 0, err
	}
	zeros := make([]byte, 1<<16)
	for left := 4*m.reserved + 4; left > 0; {
		n := min(left, int64(len(zeros)))
		if err := m.write(zeros[:n]); err != nil {
			return 0, err
		}
		left -= n
	}
	return 0, nil
}

// withSamples returns a copy of a header with another length and its CRC.
func withSamples(config []byte, samples uint32) []byte {
	out := bytes.Clone(config)
	binary.LittleEndian.PutUint32(out[14:], samples)
	binary.LittleEndian.PutUint32(out[18:], crc32.ChecksumIEEE(out[:18]))
	return out
}

// WritePacket implements media.Muxer. The packet is a frame with its CRC.
func (m *muxer) WritePacket(p media.Packet) error {
	if !m.added || m.finished {
		return errorf("no open stream")
	}
	if p.Stream != 0 {
		return errorf("no stream %d", p.Stream)
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if len(p.Data) < 5 || len(p.Data) > maxFrame {
		return errorf("%w: a frame of %d bytes", audio.ErrFormat, len(p.Data))
	}
	full := m.h.frameSamples()
	duration := p.Duration
	if duration == media.NoTime {
		duration = full
	}
	if duration < 1 || duration > full {
		return errorf("%w: a frame of %d sample frames", audio.ErrFormat, duration)
	}
	if m.samples%full != 0 {
		return errorf("%w: a frame after the short last frame", audio.ErrFormat)
	}
	if m.seeker != nil && int64(len(m.sizes)) >= m.reserved {
		return errorf("%w: more frames than the declared count", media.ErrFrameCount)
	}
	if m.samples+duration > math.MaxUint32 {
		return errorf("%w: more than %d sample frames", media.ErrFrameCount, uint32(math.MaxUint32))
	}
	if m.seeker != nil {
		if err := m.write(p.Data); err != nil {
			return err
		}
	} else {
		m.pending.Write(p.Data)
	}
	m.sizes = append(m.sizes, uint32(len(p.Data)))
	m.samples += duration
	return nil
}

// Finish implements media.Muxer. The header takes the length of the frames
// written, which the final stream must agree with.
func (m *muxer) Finish(final []media.Stream) error {
	if !m.added || m.finished {
		return errorf("no open stream")
	}
	m.finished = true
	if len(final) != 1 {
		return errorf("%w: Finish needs the final stream", media.ErrUnsupported)
	}
	h, err := parseHeader(final[0].Config)
	if err != nil {
		return err
	}
	if h.channels != m.h.channels || h.bits != m.h.bits || h.rate != m.h.rate {
		return errorf("%w: the final stream differs from the first", audio.ErrFormat)
	}
	if h.samples != 0 && int64(h.samples) != m.samples || m.seeker != nil && m.samples != m.opts.Frames {
		return errorf("%w: %d sample frames written, %d declared", media.ErrFrameCount, m.samples, max(int64(h.samples), m.opts.Frames))
	}
	if want := (m.samples + m.h.frameSamples() - 1) / m.h.frameSamples(); int64(len(m.sizes)) != want {
		return errorf("%w: %d frames for %d sample frames", media.ErrFrameCount, len(m.sizes), m.samples)
	}
	head := withSamples(final[0].Config, uint32(m.samples))
	table := make([]byte, 0, 4*len(m.sizes)+4)
	for _, size := range m.sizes {
		table = binary.LittleEndian.AppendUint32(table, size)
	}
	table = binary.LittleEndian.AppendUint32(table, crc32.ChecksumIEEE(table))
	if m.seeker == nil {
		for _, part := range [][]byte{m.tag, head, table, m.pending.Bytes()} {
			if err := m.write(part); err != nil {
				return err
			}
		}
		return nil
	}
	end, err := m.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	at := m.origin + int64(len(m.tag))
	if got, err := m.seeker.Seek(at, io.SeekStart); err != nil || got != at {
		return errorf("seek to offset %d: %w", at, firstError(err, io.ErrUnexpectedEOF))
	}
	if err := m.write(head); err != nil {
		return err
	}
	if err := m.write(table); err != nil {
		return err
	}
	if got, err := m.seeker.Seek(end, io.SeekStart); err != nil || got != end {
		return errorf("seek to offset %d: %w", end, firstError(err, io.ErrUnexpectedEOF))
	}
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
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
	if err != nil {
		return fmt.Errorf("tta: %w", err)
	}
	return nil
}
