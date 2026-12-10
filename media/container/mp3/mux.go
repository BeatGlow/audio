package mp3

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"

	core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag/id3"
)

// NewMuxer implements media.MuxContainer. A destination that cannot seek
// needs a declared frame count, because the Info frame holds the length and
// comes first; otherwise NewMuxer fails with media.ErrSeekRequired.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	m := &muxer{ctx: ctx, w: w, opts: o}
	seeker, ok := w.(io.WriteSeeker)
	if !o.FramesKnown && !ok {
		return nil, errorf("%w: an unknown input frame count", media.ErrSeekRequired)
	}
	if ok {
		origin, err := seeker.Seek(0, io.SeekCurrent)
		switch {
		case err == nil && origin >= 0:
			m.seeker, m.origin = seeker, origin
		case !o.FramesKnown:
			return nil, errorf("%w: invalid stream offset %d: %w", media.ErrSeekRequired, origin, err)
		}
	}
	return m, nil
}

// lameTag is the encoder name the Info frame carries. A reader takes the
// frame's delay and padding fields from any name that starts with LAME.
const lameTag = "LAME-BG01"

type muxer struct {
	ctx    context.Context
	w      io.Writer
	opts   media.MuxOptions
	seeker io.WriteSeeker // Set when the Info frame can be rewritten.
	origin int64

	added  bool
	stream media.Stream
	id3    []byte
	done   bool

	// The Info frame, which comes from the first packet's header.
	started bool
	noInfo  bool // The frame is too small for an Info tag.
	info    []byte
	infoAt  int64      // Offset of the Info frame in the output.
	hdr     core.Frame // Of the first frame.
	side    int        // Side information bytes of the frames.
	first   byte       // Bitrate index of the first frame.
	vbr     bool
	written []byte // The Info frame as written, to see if Finish changes it.

	packets int64
	bytes   int64 // Bytes of the audio frames.
}

var _ media.Muxer = (*muxer)(nil)

// AddStream implements media.Muxer. The file holds one stream of the codec
// mp3.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.done {
		return 0, errorf("%w", io.ErrClosedPipe)
	}
	if m.added {
		return 0, errorf("%w: an MP3 file holds one stream", media.ErrUnsupported)
	}
	if s.Codec != CodecMP3 {
		return 0, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	tagBytes, err := id3.Encode(m.ctx, m.opts.Metadata, id3.Options{Strict: m.opts.Strict})
	if err != nil {
		return 0, errorf("%w", err)
	}
	m.id3, m.stream, m.added = tagBytes, s, true
	return 0, nil
}

// WritePacket implements media.Muxer. The first packet starts the file with
// the ID3 tag and the Info frame.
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
	free := core.IsFreeFormat(p.Data)
	unpadded := 0
	if free {
		unpadded = len(p.Data) - int(p.Data[2]>>1&1)
	}
	if len(p.Data) < core.HeaderSize || !core.IsLayerIIIHeader(p.Data) {
		return errorf("%w: the packet is not a Layer III frame", core.ErrCorruptStream)
	}
	info, _, err := core.Parse(p.Data, unpadded)
	if err != nil {
		return errorf("%w", err)
	}
	if len(p.Data) != info.Bytes {
		return errorf("%w: a frame of %d bytes in a packet of %d", core.ErrCorruptStream, info.Bytes, len(p.Data))
	}
	if !m.started {
		if err := m.start(p.Data, info, free); err != nil {
			return err
		}
	} else if !free && p.Data[2]>>4 != m.first {
		m.vbr = true
	}
	if err := writeAll(m.w, p.Data); err != nil {
		return errorf("%w", err)
	}
	m.packets++
	m.bytes += int64(len(p.Data))
	return nil
}

// start writes the tag and the Info frame, built from the header of the
// first frame without its padding bit.
func (m *muxer) start(first []byte, info core.Frame, free bool) error {
	m.started = true
	m.first, m.hdr = first[2]>>4, info
	m.side = core.SideInfoSize(info.SampleRate, info.Channels)
	if len(m.id3) > 0 {
		if err := writeAll(m.w, m.id3); err != nil {
			return errorf("%w", err)
		}
	}
	m.infoAt = m.origin + int64(len(m.id3))
	size := info.Bytes - int(first[2]>>1&1)
	if free || size < core.HeaderSize+m.side+infoTail {
		m.noInfo = true
		return nil
	}
	m.info = make([]byte, size)
	copy(m.info, first[:core.HeaderSize])
	m.info[1] |= 1  // No CRC.
	m.info[2] &^= 2 // No padding.
	if m.opts.FramesKnown {
		// The encoder drains its filterbank with one more frame than the
		// input needs.
		spf := int64(info.Samples)
		audioFrames := (m.opts.Frames+spf-1)/spf + 1
		m.fill(audioFrames, m.cadenceBytes(audioFrames), true)
	} else {
		m.fill(0, 0, false)
	}
	m.written = append([]byte(nil), m.info...)
	if err := writeAll(m.w, m.info); err != nil {
		return errorf("%w", err)
	}
	return nil
}

// infoTail is what an Info frame needs after the side information: the Xing
// fields and the LAME block with its CRC.
const infoTail = 16 + 36

// cadenceBytes returns the bytes of the Info frame and audioFrames frames
// after it in a constant-bitrate stream, where the padding bit follows the
// slot cadence of the encoder.
func (m *muxer) cadenceBytes(audioFrames int64) int64 {
	slots := int64(m.hdr.Samples/8) * int64(m.hdr.Bitrate)
	rate := int64(m.hdr.SampleRate)
	total := audioFrames + 1
	return total*(slots/rate) + total*(slots%rate)/rate
}

// fill writes the Info frame fields. Without lame set it leaves the LAME
// block empty, so a reader finds a count and no trims.
func (m *muxer) fill(audioFrames, streamBytes int64, lame bool) {
	f := m.info[core.HeaderSize+m.side:]
	clear(f)
	name := "Info"
	if m.vbr {
		name = "Xing"
	}
	copy(f, name)
	binary.BigEndian.PutUint32(f[4:], 3) // Frames and bytes.
	binary.BigEndian.PutUint32(f[8:], uint32(audioFrames))
	binary.BigEndian.PutUint32(f[12:], uint32(streamBytes))
	if !lame || m.stream.PreSkip < core.LAMEDecoderDelay || m.stream.Frames < 0 {
		return
	}
	delay := min(m.stream.PreSkip-core.LAMEDecoderDelay, 0xfff)
	padding := max(min(audioFrames*int64(m.hdr.Samples)-delay-m.stream.Frames, 0xfff), 0)
	block := f[16:]
	copy(block, lameTag)
	block[9] = 1 // Info tag revision 0, constant bitrate.
	if m.vbr {
		block[9] = 4
	}
	block[21] = byte(delay >> 4)
	block[22] = byte(delay&15)<<4 | byte(padding>>8)
	block[23] = byte(padding)
	binary.BigEndian.PutUint32(block[28:], uint32(streamBytes))
	crcEnd := core.HeaderSize + m.side + 16 + 34
	binary.BigEndian.PutUint16(m.info[crcEnd:], core.InfoCRC(m.info[:crcEnd]))
}

// Finish implements media.Muxer. The Info frame gets the final length from
// the stream's description: PreSkip is the delay and Frames the presented
// length, which together give the padding.
func (m *muxer) Finish(final []media.Stream) error {
	if m.done || !m.added {
		return errorf("%w", io.ErrClosedPipe)
	}
	m.done = true
	if len(final) > 0 {
		m.stream.PreSkip, m.stream.Frames = final[0].PreSkip, final[0].Frames
	}
	if !m.started || m.noInfo {
		return nil
	}
	if m.opts.FramesKnown && len(final) > 0 && m.stream.Frames != media.NoTime && m.stream.Frames != m.opts.Frames {
		return errorf("%w: wrote %d of the declared %d frames", media.ErrFrameCount, m.stream.Frames, m.opts.Frames)
	}
	m.fill(m.packets, int64(len(m.info))+m.bytes, true)
	if string(m.info) == string(m.written) {
		return nil
	}
	if m.seeker == nil {
		return errorf("%w: wrote %d frames, which the declared length does not predict", media.ErrFrameCount, m.packets)
	}
	end := m.infoAt + int64(len(m.info)) + m.bytes
	if err := seekTo(m.seeker, m.infoAt); err != nil {
		return errorf("%w", err)
	}
	if err := writeAll(m.w, m.info); err != nil {
		return errorf("%w", err)
	}
	// An append-only file can seek successfully while its writes still go to
	// the end. Make sure the overwrite advanced from the Info offset.
	if pos, err := m.seeker.Seek(0, io.SeekCurrent); err != nil || pos != m.infoAt+int64(len(m.info)) {
		return errorf("%w: the Info frame was written at the wrong place", errors.Join(media.ErrSeekRequired, err))
	}
	if err := seekTo(m.seeker, end); err != nil {
		return errorf("%w", err)
	}
	return nil
}

// Abort implements media.Muxer. Nothing more is written.
func (m *muxer) Abort() error {
	m.done = true
	return nil
}

func seekTo(s io.Seeker, offset int64) error {
	got, err := s.Seek(offset, io.SeekStart)
	if err == nil && got != offset {
		err = fmt.Errorf("seek to file offset %d reached %d", offset, got)
	}
	return err
}

func writeAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}
