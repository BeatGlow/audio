package mp3

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	core "github.com/BeatGlow/audio/internal/mp3"
)

// frameReader finds the frames of an MP3 stream. The first frame must start
// the input, and once the stream is synchronized only known metadata or zero
// padding may stand between frames.
type frameReader struct {
	ctx     context.Context
	r       *bufio.Reader
	readErr error // The terminal error of the input, kept until its buffered frames are read.
	free    int   // The unpadded size of free-format frames, or zero.
	synced  bool  // A frame has been read.
	pos     int64 // The offset of the next unread byte.
}

// point starts reading src, which begins at offset pos of the input.
func (f *frameReader) point(src io.Reader, pos int64) {
	src = contextReader{f.ctx, src}
	if f.r == nil {
		f.r = bufio.NewReaderSize(src, core.ResyncWindow)
	} else {
		f.r.Reset(src)
	}
	f.readErr, f.pos = nil, pos
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// peek keeps a terminal read error until the complete frames already in the
// buffer have been delivered, because Peek clears the buffered error.
func (f *frameReader) peek(window int) ([]byte, error) {
	if f.readErr != nil {
		data, _ := f.r.Peek(min(window, f.r.Buffered()))
		return data, f.readErr
	}
	data, err := f.r.Peek(window)
	f.readErr = err
	return data, err
}

func (f *frameReader) discard(n int) error {
	got, err := f.r.Discard(n)
	f.pos += int64(got)
	return err
}

// next returns the next frame and its offset in the input. The frame stays
// valid until the next call. It returns io.EOF at the clean end of the input.
func (f *frameReader) next() (frame []byte, offset int64, info core.Frame, err error) {
	var discarded, tags, tagBytes int
	for {
		if err := f.ctx.Err(); err != nil {
			return nil, 0, info, err
		}
		prefix, err := f.peek(core.HeaderSize)
		if len(prefix) == 0 {
			return nil, 0, info, err
		}
		if core.IsLayerIIIHeader(prefix) {
			return f.audioFrame(prefix)
		}
		if !f.synced || prefix[0] == 0xff {
			return nil, 0, info, frameReadError(err)
		}
		data, err := f.peek(core.MaxFrameBytes)
		size := core.TrailerPrefixSize(data)
		if size == 0 {
			return nil, 0, info, frameReadError(err)
		}
		if data[0] == 0 {
			discarded += size
		} else {
			tags++
			tagBytes += size
		}
		if discarded > core.ResyncBudget || tags > core.MaxLeadingTags || tagBytes > core.MaxLeadingTagBytes {
			return nil, 0, info, frameReadError(err)
		}
		if err != nil {
			size = min(size, len(data))
		}
		if err := f.discard(size); err != nil {
			return nil, 0, info, err
		}
	}
}

func (f *frameReader) audioFrame(prefix []byte) ([]byte, int64, core.Frame, error) {
	var none core.Frame
	free := core.IsFreeFormat(prefix)
	if f.synced && free != (f.free != 0) {
		return nil, 0, none, fmt.Errorf("%w: free-format framing changed", core.ErrCorruptStream)
	}
	if free && f.free == 0 {
		lookahead, err := f.peek(core.FreeFormatLookahead)
		f.free = core.InferFreeFormatSize(lookahead)
		if f.free == 0 {
			return nil, 0, none, frameReadError(err)
		}
		prefix = lookahead[:core.HeaderSize]
	}
	info, sideStart, err := core.Parse(prefix, f.free)
	if err != nil {
		return nil, 0, none, err
	}
	if info.Bytes < sideStart+info.SideInfoBytes() {
		return nil, 0, none, fmt.Errorf("%w: frame too short for side information", core.ErrCorruptStream)
	}
	frame, err := f.peek(info.Bytes)
	if len(frame) != info.Bytes {
		return nil, 0, none, frameReadError(err)
	}
	offset := f.pos
	// Peek has buffered the whole frame, and Discard does not overwrite it.
	_ = f.discard(info.Bytes)
	f.synced = true
	return frame, offset, info, nil
}

func frameReadError(err error) error {
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return fmt.Errorf("%w: invalid or incomplete Layer III frame", core.ErrCorruptStream)
}
