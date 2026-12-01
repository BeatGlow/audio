// Package pcm adapts native PCM producers to audio decoder backends.
package pcm

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

type pcmDecoder[T any] interface {
	PCMFormat() audio.Format
	Close() error
	NextBlock() (T, error)
}

type streamingPCMDecoder[T any] interface {
	pcmDecoder[T]
	BufferedInput() int
}

// OpenPCM prepares a direct PCM-producing decoder with file or stream metadata.
// Pass a nil openWithTags for streams without embedded tags.
func OpenPCM[T any, D streamingPCMDecoder[T]](ctx context.Context, input io.Reader, cfg audio.DecodeConfig, name string,
	open func(context.Context, io.Reader) (D, error),
	openWithTags func(context.Context, io.Reader) (D, tagdata.Result, error),
	readTags func(io.ReaderAt, int64) (tagdata.Result, error),
) (audio.DecodeBackend, error) {
	if cfg.ICYInterval == 0 {
		if seeker, ok := input.(io.ReadSeeker); ok {
			if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
				return OpenPCMFile(ctx, seeker, start, name, func(ctx context.Context, file *io.SectionReader) (D, error) {
					return open(ctx, file)
				}, readTags)
			}
		}
	}
	icy, offset := tagdata.ICYContinuation(ctx)
	if icy == nil && cfg.ICYInterval > 0 {
		icy = tagdata.NewICYReader(ctx, input, cfg.ICYInterval)
		input = icy
	}
	counter := &countedInput{ctx: ctx, Reader: input, offset: offset}
	var tags tagdata.Result
	var d D
	var err error
	if openWithTags == nil {
		d, err = open(ctx, counter)
	} else {
		d, tags, err = openWithTags(ctx, counter)
	}
	if err != nil {
		return audio.DecodeBackend{}, PCMError("open", name, err)
	}
	state := tagdata.NewPlaybackMetadata(tags, cfg.ICYStationName, icy,
		func() int64 { return counter.offset }, d.BufferedInput, counter.offset-int64(d.BufferedInput()))
	return PCMBackend(d, name, state), nil
}

// OpenSeekablePCM prepares a decoder for a format that needs random access.
func OpenSeekablePCM[T any, D pcmDecoder[T]](ctx context.Context, input io.Reader, cfg audio.DecodeConfig, name string,
	open func(context.Context, *io.SectionReader) (D, error), readTags func(io.ReaderAt, int64) (tagdata.Result, error),
) (audio.DecodeBackend, error) {
	if cfg.ICYInterval == 0 {
		if seeker, ok := input.(io.ReadSeeker); ok {
			if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
				return OpenPCMFile(ctx, seeker, start, name, open, readTags)
			}
		}
	}
	return audio.DecodeBackend{}, PCMError("open", name, audio.ErrSeekRequired)
}

// OpenPCMFile opens a decoder on a bounded section at the given input position.
func OpenPCMFile[T any, D pcmDecoder[T]](ctx context.Context, input io.ReadSeeker, start int64, name string,
	open func(context.Context, *io.SectionReader) (D, error), readTags func(io.ReaderAt, int64) (tagdata.Result, error),
) (audio.DecodeBackend, error) {
	end, err := input.Seek(0, io.SeekEnd)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	if _, err := input.Seek(start, io.SeekStart); err != nil {
		return audio.DecodeBackend{}, err
	}
	if start < 0 || end < start {
		return audio.DecodeBackend{}, io.ErrUnexpectedEOF
	}
	file := io.NewSectionReader(tagdata.WithReadContext(ctx, tagdata.ReaderAt(input)), start, end-start)
	d, err := open(ctx, file)
	if err != nil {
		return audio.DecodeBackend{}, PCMError("open", name, err)
	}
	var tags tagdata.Result
	if readTags != nil {
		// Optional malformed tags do not prevent audio playback.
		tags, _ = readTags(file, file.Size())
	}
	if err := ctx.Err(); err != nil {
		return audio.DecodeBackend{}, errors.Join(err, d.Close())
	}
	return PCMBackend(d, name, tagdata.NewPlaybackMetadata(tags, "", nil, nil, nil, 0)), nil
}

// PCMBackend adapts a native decoder to audio's backend callbacks.
func PCMBackend[T any](d pcmDecoder[T], name string, metadata *tagdata.PlaybackMetadata) audio.DecodeBackend {
	backend := audio.DecodeBackend{
		Format:              d.PCMFormat(),
		Close:               d.Close,
		Metadata:            metadata.Metadata,
		TakeMetadataUpdates: metadata.TakeUpdates,
		Read: func() (any, error) {
			block, err := d.NextBlock()
			metadata.AfterRead(block, err)
			return block, PCMError("decode", name, err)
		},
	}
	if counter, ok := any(d).(audio.FrameCounter); ok {
		backend.FrameCount = counter.FrameCount
	}
	if capability, ok := any(d).(interface{ CanSeek() bool }); ok && !capability.CanSeek() {
		return backend
	}
	if seeker, ok := any(d).(audio.FrameSeeker); ok {
		backend.SeekFrame = func(frame int64) error {
			if err := seeker.SeekFrame(frame); err != nil {
				return PCMError("seek", name, err)
			}
			metadata.AfterSeek(frame)
			return nil
		}
	}
	return backend
}

// PCMError adds operation and format context to a codec error.
func PCMError(operation, name string, err error) error {
	switch err {
	case nil, io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	default:
		return fmt.Errorf("codec: %s %s: %w", operation, name, err)
	}
}

type countedInput struct {
	ctx context.Context
	io.Reader
	offset int64
}

func (r *countedInput) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.Reader.Read(p)
	r.offset += int64(n)
	return n, err
}

// NativePCMBackend adapts typed or mixed native PCM decoder blocks.
func NativePCMBackend(decoder interface {
	PCMFormat() audio.Format
	Close() error
}, format string, metadata *tagdata.PlaybackMetadata) (audio.DecodeBackend, error) {
	switch decoder := decoder.(type) {
	case interface {
		PCMFormat() audio.Format
		Close() error
		NextBlock() (audio.Buffer[int32], error)
	}:
		return PCMBackend(decoder, format, metadata), nil
	case interface {
		PCMFormat() audio.Format
		Close() error
		NextBlock() (audio.Buffer[float32], error)
	}:
		return PCMBackend(decoder, format, metadata), nil
	case interface {
		PCMFormat() audio.Format
		Close() error
		NextBlock() (any, error)
	}:
		return PCMBackend(decoder, format, metadata), nil
	default:
		return audio.DecodeBackend{}, errors.Join(audio.ErrUnsupportedFormat, decoder.Close())
	}
}

// DecodePacket decodes a packet into the codec's native PCM representation.
func DecodePacket(d any, packet []byte) (any, error) {
	switch d := d.(type) {
	case interface {
		Decode([]byte) (audio.Buffer[int32], error)
	}:
		return d.Decode(packet)
	case interface {
		Decode([]byte) (audio.Buffer[float32], error)
	}:
		return d.Decode(packet)
	case interface{ Decode([]byte) (any, error) }:
		return d.Decode(packet)
	default:
		return nil, audio.ErrUnsupportedFormat
	}
}
