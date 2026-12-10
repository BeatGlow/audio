package mp4

import (
	"context"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// aacPacketFrames is the length of an AAC-LC access unit, in ticks of the
// sampling rate.
const aacPacketFrames = 1024

// NewMuxer implements media.MuxContainer. The destination must seek, so that
// Finish can write the size of the media data. The file holds the file type, one
// media data box with a 64-bit size, and a movie box at the end with a single
// chunk.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	ws, ok := w.(io.WriteSeeker)
	if !ok {
		return nil, fmt.Errorf("mp4: %w", media.ErrSeekRequired)
	}
	return &muxer{ctx: ctx, w: ws, opts: o}, nil
}

type muxer struct {
	ctx    context.Context
	w      io.WriteSeeker
	opts   media.MuxOptions
	wr     *m4a.Writer
	codec  media.CodecID
	meta   []byte
	last   int64         // Duration of the last packet.
	runs   []m4a.TimeRun // Packet durations of a FLAC stream.
	count  int
	failed bool
	done   bool
}

// AddStream checks the stream and writes the file type and the start of the
// media data. The container holds one stream.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	switch {
	case m.done:
		return 0, fmt.Errorf("mp4: %w", io.ErrClosedPipe)
	case m.wr != nil:
		return 0, fmt.Errorf("mp4: %w: one stream only", media.ErrUnsupported)
	case !(Container{}).Accepts(s.Codec):
		return 0, fmt.Errorf("mp4: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	switch s.Codec {
	case CodecAAC:
		if err := checkAAC(s); err != nil {
			return 0, err
		}
	case CodecFLAC:
		if err := checkFLAC(s); err != nil {
			return 0, err
		}
	}
	meta, err := m4a.EncodeMetadata(m.ctx, m.opts.Metadata, m.opts.Strict)
	if err != nil {
		return 0, err
	}
	start, err := m.w.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, fmt.Errorf("mp4: %w: %w", media.ErrSeekRequired, err)
	}
	wr, err := m4a.StartWriter(m.w, start)
	if err != nil {
		return 0, err
	}
	m.wr, m.codec, m.meta = wr, s.Codec, meta
	return 0, nil
}

// checkAAC accepts the configurations of AAC-LC.
func checkAAC(s media.Stream) error {
	asc, err := mpeg4audio.ParseASC(s.Config)
	if err != nil {
		return fmt.Errorf("mp4: %w: %w", media.ErrUnsupported, err)
	}
	if asc.ObjectType != 2 || asc.SBR == 1 || asc.PS == 1 || asc.FrameLengthFlag {
		return fmt.Errorf("mp4: %w: only AAC-LC with 1024-sample frames is written", media.ErrUnsupported)
	}
	if len(s.Format.Layout) == 0 || s.Format.RateHz < 1 {
		return fmt.Errorf("mp4: %w: no format for the AAC stream", audio.ErrFormat)
	}
	return nil
}

// WritePacket appends one access unit.
func (m *muxer) WritePacket(p media.Packet) error {
	if m.done || m.wr == nil || m.failed {
		return fmt.Errorf("mp4: %w", io.ErrClosedPipe)
	}
	if p.Stream != 0 {
		return fmt.Errorf("mp4: %w: stream %d", media.ErrUnsupported, p.Stream)
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if m.codec == CodecFLAC && (p.Duration <= 0 || p.Duration > math.MaxUint32) {
		return fmt.Errorf("mp4: %w: a FLAC packet needs its duration", audio.ErrFormat)
	}
	if err := m.wr.WritePacket(p.Data); err != nil {
		m.failed = true
		return err
	}
	if m.codec == CodecFLAC {
		d := uint32(p.Duration)
		if n := len(m.runs); n > 0 && m.runs[n-1].Delta == d && m.runs[n-1].Count < math.MaxUint32 {
			m.runs[n-1].Count++
		} else {
			m.runs = append(m.runs, m4a.TimeRun{Count: 1, Delta: d})
		}
	}
	m.count++
	m.last = p.Duration
	return nil
}

// Finish writes the movie box from the final stream and the media data size.
func (m *muxer) Finish(final []media.Stream) error {
	if m.done || m.wr == nil {
		return fmt.Errorf("mp4: %w", io.ErrClosedPipe)
	}
	if m.failed {
		return fmt.Errorf("mp4: %w: a packet failed", io.ErrClosedPipe)
	}
	if len(final) != 1 {
		return fmt.Errorf("mp4: %w: %d final streams for one", media.ErrUnsupported, len(final))
	}
	m.done = true
	s := final[0]
	channels, rate := len(s.Format.Layout), s.Format.RateHz
	if channels < 1 || rate < 1 || uint64(rate) > math.MaxUint32 {
		return fmt.Errorf("mp4: %w: no format for the final stream", audio.ErrFormat)
	}
	if m.codec == CodecAAC {
		return m.finishAAC(s, channels, rate)
	}
	if m.codec == CodecFLAC {
		return m.wr.FinishFLAC(m4a.FLACDescription{
			Rate:       uint32(rate),
			Channels:   uint16(channels),
			Depth:      uint16(s.Format.Encoding.Bits),
			StreamInfo: s.Config,
			Runs:       m.runs,
		}, m.meta)
	}
	if len(s.Config) != 24 {
		return fmt.Errorf("mp4: %w: ALAC configuration of %d bytes", media.ErrUnsupported, len(s.Config))
	}
	final0 := uint32(0)
	if m.count > 0 && m.last > 0 && m.last < alac.FramesPerPacket {
		final0 = uint32(m.last)
	}
	desc := m4a.AudioDescription{
		Rate:            uint32(rate),
		Channels:        uint16(channels),
		Depth:           uint16(s.Format.Encoding.Bits),
		Cookie:          s.Config,
		FramesPerPacket: alac.FramesPerPacket,
		FinalFrames:     final0,
	}
	if channels > 2 {
		desc.LayoutTag = alac.ChannelLayoutTag(channels)
	}
	return m.wr.Finish(desc, m.meta)
}

func (m *muxer) finishAAC(s media.Stream, channels, rate int) error {
	encoded := int64(m.count) * aacPacketFrames
	priming := int64(0)
	if m.count > 0 {
		priming = min(max(s.PreSkip, 0), encoded)
	}
	frames := s.Frames
	if frames == media.NoTime {
		frames = encoded - priming
	}
	if frames < 0 {
		return fmt.Errorf("mp4: %w: negative length", audio.ErrFormat)
	}
	return m.wr.FinishAAC(m4a.AACDescription{
		Rate:               uint32(rate),
		Channels:           uint16(channels),
		Config:             s.Config,
		FramesPerPacket:    aacPacketFrames,
		Priming:            uint32(priming),
		PresentationFrames: uint64(frames),
	}, m.meta)
}

// Abort releases the muxer. The destination keeps what was written.
func (m *muxer) Abort() error {
	m.done = true
	return nil
}
