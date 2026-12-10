package caf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	core "github.com/BeatGlow/audio/internal/alac"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// NewMuxer implements media.MuxContainer. Any destination works. A seekable
// one gets a data chunk of size -1 first, which Finish patches. A forward-only
// one gets fixed-size formats as a streamed data chunk, with its exact size when
// the frame count is declared and -1 otherwise. Variable-size packets cannot
// stream, because the packet table must come before an unbounded data chunk, so
// the muxer holds the audio in memory until Finish.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if o.FramesKnown && o.Frames < 0 {
		return nil, fmt.Errorf("caf: %w: %d", media.ErrFrameCount, o.Frames)
	}
	m := &muxer{ctx: ctx, w: w, opts: o}
	if seeker, ok := w.(io.WriteSeeker); ok {
		// A pipe or terminal has the method and fails the call.
		if origin, err := seeker.Seek(0, io.SeekCurrent); err == nil && origin >= 0 {
			m.seeker, m.origin = seeker, origin
		}
	}
	info, err := buildInfo(ctx, o.Metadata, o.Strict)
	if err != nil {
		return nil, err
	}
	m.info = info
	return m, nil
}

type muxer struct {
	ctx    context.Context
	w      io.Writer
	seeker io.WriteSeeker
	origin int64
	opts   media.MuxOptions
	info   []byte

	added  bool
	stream media.Stream
	desc   desc
	layout []byte
	codec  media.CodecID

	fixed      bool // Packets are runs of fixed-size units.
	spool      bool // The file is written in order at Finish.
	unitBytes  int64
	unitFrames int64

	head       []byte // The file header and the chunks before the data chunk.
	kukiAt     int    // Offset of the cookie in head, or -1.
	dataSizeAt int64  // Offset of the data chunk size in the output.

	sizes     []int64 // Packet sizes of variable-size packets.
	data      bytes.Buffer
	dataBytes int64
	packets   int64
	frames    int64 // Frames the packets written decode to.
	trim      int64 // Frames the packets ask to drop from their ends.
	finished  bool
}

// AddStream writes the chunks before the audio. The container holds one
// stream.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.added {
		return 0, fmt.Errorf("caf: %w: one stream per file", media.ErrUnsupported)
	}
	d, err := describe(s)
	if err != nil {
		return 0, err
	}
	layout, err := encodeLayout(s.Format.Layout)
	if err != nil {
		return 0, err
	}
	m.stream, m.desc, m.layout, m.codec = s, d, layout, s.Codec
	m.fixed = d.bytesPerPacket != 0 && d.framesPerPacket != 0
	m.unitBytes, m.unitFrames = int64(d.bytesPerPacket), int64(d.framesPerPacket)
	m.kukiAt = -1
	if m.seeker == nil {
		// A table is needed before audio of unknown size can be framed.
		padded := s.Codec == ima4 && (!m.opts.FramesKnown || m.opts.Frames%ima4Frames != 0)
		m.spool = !m.fixed || padded
	}
	m.head = m.buildHead(s.Config)
	if m.spool {
		m.added = true
		return 0, nil
	}
	size := int64(unknownSize)
	if m.seeker == nil && m.opts.FramesKnown {
		units := (m.opts.Frames + m.unitFrames - 1) / m.unitFrames
		size = editCountSize + units*m.unitBytes
	}
	out := m.head
	m.dataSizeAt = m.origin + int64(len(out)) + 4
	out = appendChunkHeader(out, "data", size)
	out = append(out, 0, 0, 0, 0)
	if err := m.write(out); err != nil {
		return 0, err
	}
	m.added = true
	return 0, nil
}

func appendChunkHeader(dst []byte, kind string, size int64) []byte {
	dst = append(dst, kind...)
	return binary.BigEndian.AppendUint64(dst, uint64(size))
}

func appendChunk(dst []byte, kind string, body []byte) []byte {
	return append(appendChunkHeader(dst, kind, int64(len(body))), body...)
}

// buildHead lays out the file header and the chunks before the audio.
func (m *muxer) buildHead(config []byte) []byte {
	h := []byte("caff\x00\x01\x00\x00")
	h = appendChunk(h, "desc", m.desc.marshal())
	if m.layout != nil {
		h = appendChunk(h, "chan", m.layout)
	}
	if m.codec == alac {
		s := m.stream
		s.Config = config
		h = appendChunkHeader(h, "kuki", int64(len(cookie(s))))
		m.kukiAt = len(h)
		h = append(h, cookie(s)...)
	}
	if m.info != nil {
		h = appendChunk(h, "info", m.info)
	}
	return h
}

// WritePacket writes whole units of fixed-size formats, or any packet of a
// format with packets of variable size.
func (m *muxer) WritePacket(p media.Packet) error {
	if !m.added || m.finished {
		return errors.New("caf: no open stream")
	}
	if p.Stream != 0 {
		return fmt.Errorf("caf: no stream %d", p.Stream)
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	n := int64(len(p.Data))
	if m.fixed {
		if n%m.unitBytes != 0 {
			return fmt.Errorf("caf: %w: packet of %d bytes is not a whole number of %d-byte units", audio.ErrFormat, n, m.unitBytes)
		}
		m.frames += n / m.unitBytes * m.unitFrames
	} else {
		if n == 0 {
			return fmt.Errorf("caf: %w: empty packet", audio.ErrFormat)
		}
		m.sizes = append(m.sizes, n)
		duration := p.Duration
		if duration == media.NoTime || duration <= 0 {
			duration = m.unitFrames
		}
		m.frames += duration
		m.trim += min(max(p.TrimEnd, 0), duration)
	}
	m.packets++
	m.dataBytes += n
	if m.spool {
		m.data.Write(p.Data)
		return nil
	}
	return m.write(p.Data)
}

// Finish writes the packet table when the format needs one and completes
// the file. A declared frame count must match the frames written.
func (m *muxer) Finish(final []media.Stream) error {
	if !m.added || m.finished {
		return errors.New("caf: no open stream")
	}
	m.finished = true
	s := m.stream
	if len(final) == 1 {
		s = final[0]
	}
	valid, priming := m.frames-m.trim, int64(0)
	if len(final) == 1 {
		priming = min(max(s.PreSkip, 0), m.frames)
		valid = m.frames - m.trim - priming
		if s.Frames != media.NoTime && s.Frames >= 0 {
			valid = s.Frames
		}
	}
	if m.opts.FramesKnown && valid != m.opts.Frames {
		return fmt.Errorf("caf: %w: wrote %d frames for %d declared", media.ErrFrameCount, valid, m.opts.Frames)
	}
	// The remainder is what the last packet decodes to beyond the valid
	// frames. A short last packet, as ALAC encodes it, has none: afconvert
	// writes the nominal packet length instead, which ffmpeg then trims a
	// second time from the short packet.
	remainder := max(m.frames-priming-valid, 0)
	table := !m.fixed || remainder != 0 || priming != 0
	var pakt []byte
	if table {
		pakt = m.buildPakt(valid, priming, remainder)
	}
	config := s.Config
	if len(config) != core.ConfigSize {
		config = m.stream.Config
	}

	if m.spool {
		return m.finishSpool(config, pakt)
	}
	if m.seeker == nil {
		return nil
	}
	if pakt != nil {
		if err := m.write(appendChunk(nil, "pakt", pakt)); err != nil {
			return err
		}
	}
	end, err := m.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if err := m.patch(m.dataSizeAt, binary.BigEndian.AppendUint64(nil, uint64(editCountSize+m.dataBytes))); err != nil {
		return err
	}
	if m.kukiAt >= 0 {
		if err := m.patch(m.origin+int64(m.kukiAt), m.cookieFor(config)); err != nil {
			return err
		}
	}
	return m.seek(end)
}

func (m *muxer) cookieFor(config []byte) []byte {
	s := m.stream
	s.Config = config
	return cookie(s)
}

// finishSpool writes the whole file for a forward-only destination.
func (m *muxer) finishSpool(config, pakt []byte) error {
	out := m.buildHead(config)
	if pakt != nil {
		out = appendChunk(out, "pakt", pakt)
	}
	out = appendChunkHeader(out, "data", editCountSize+m.dataBytes)
	out = append(out, 0, 0, 0, 0)
	if err := m.write(out); err != nil {
		return err
	}
	return m.write(m.data.Bytes())
}

// buildPakt builds the packet table. Packets of fixed size, such as IMA4,
// have a table of the header alone.
func (m *muxer) buildPakt(valid, priming, remainder int64) []byte {
	o := binary.BigEndian
	b := make([]byte, paktHeaderSize, paktHeaderSize+len(m.sizes)*2)
	// Core Audio rejects a table that counts packets of a fixed size. Its
	// own tools write zero there.
	if !m.fixed {
		o.PutUint64(b, uint64(m.packets))
	}
	o.PutUint64(b[8:], uint64(valid))
	o.PutUint32(b[16:], uint32(int32(priming)))
	o.PutUint32(b[20:], uint32(int32(remainder)))
	for _, size := range m.sizes {
		b = appendVLQ(b, uint64(size))
	}
	return b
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
		err = fmt.Errorf("caf: seek to offset %d reached %d", offset, got)
	}
	return err
}

func (m *muxer) patch(offset int64, data []byte) error {
	if err := m.seek(offset); err != nil {
		return err
	}
	return m.write(data)
}
