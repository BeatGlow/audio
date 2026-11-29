package audiocodec

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/codecpcm"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
)

// BlockDecoder pulls native PCM synchronously, on one goroutine at a time.
type BlockDecoder interface {
	PCMFormat() audio.Format

	// NextBlock returns a nonempty block or a terminal error. End of input is
	// io.EOF. Reading and decoding happen on the caller's goroutine.
	NextBlock() (codecpcm.Block, error)

	// Close releases decoder resources. The input remains caller-owned.
	Close() error
}

// FrameCounter optionally reports the decoded presentation frame count. The
// boolean is false when the count is unavailable.
type FrameCounter interface {
	FrameCount() (int64, bool)
}

// FrameSeeker optionally seeks to an exact zero-based presentation frame.
// Seeking to the frame count positions the decoder at the end of its input.
type FrameSeeker interface {
	SeekFrame(int64) error
}

// ErrSeekRequired indicates that the container needs random access.
var ErrSeekRequired = audio.ErrSeekRequired

// Open opens FLAC, WAVE, MP3, AIFF/AIFC, AAC-LC (ADTS or MP4), ALAC
// (progressive MP4), or Matroska/WebM (PCM, FLAC, AAC, or Opus). AIFF, MP4,
// and Matroska require a seekable reader. The audio starts at r's current
// position, and the caller keeps r open until done with the decoder.
func Open(ctx context.Context, r io.Reader) (BlockDecoder, error) {
	return openWithFallback(ctx, r, nil, nil)
}

// Fallback opens additional formats from the beginning of unrecognized input.
type Fallback func(context.Context, io.Reader) (BlockDecoder, error)

func openWithFallback(ctx context.Context, r io.Reader, fallback Fallback, registered func(string) bool) (BlockDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrUnsupportedFormat
	}
	if source, ok := r.(io.ReadSeeker); ok {
		start, err := source.Seek(0, io.SeekCurrent)
		if err == nil {
			return openSeekableBlocks(ctx, source, start, fallback, registered)
		}
		// Pipes can implement Seek while rejecting it.
	}
	return openSequentialBlocks(ctx, r, fallback)
}

func openSeekableBlocks(ctx context.Context, source io.ReadSeeker, start int64, fallback Fallback, registered func(string) bool) (BlockDecoder, error) {
	end, err := source.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := source.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	if start < 0 || end < start {
		return nil, io.ErrUnexpectedEOF
	}
	reader, ok := source.(io.ReaderAt)
	if !ok {
		reader = seekerAt{source}
	}
	input := io.NewSectionReader(contextReaderAt{ctx, reader}, start, end-start)
	header, err := detectAudioFile(input, input.Size())
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	if !registeredFile(registered, header) {
		return nil, ErrUnsupportedFormat
	}
	switch header.kind {
	case audioFileWAV:
		decoder, err := wave.Open(ctx, input)
		if err != nil {
			return nil, err
		}
		return waveBlocks(decoder), nil
	case audioFileFLAC, audioFileMP3:
		return openNativeBlocks(ctx, input)
	case audioFileAIFF, audioFileAIFC:
		return openAIFF(ctx, input, header.kind == audioFileAIFC)
	case audioFileADTS:
		return openADTS(ctx, io.NewSectionReader(input, header.offset, input.Size()-header.offset))
	case audioFileMP4:
		if header.format.Codec != CodecAAC && (registered == nil || registered("ALAC")) {
			decoder, err := openALAC(ctx, input)
			if err == nil {
				return decoder, nil
			}
			if !errors.Is(err, ErrUnsupportedFormat) || header.format.Codec == CodecALAC {
				return nil, err
			}
		}
		if registered != nil && !registered("AAC") {
			return nil, ErrUnsupportedFormat
		}
		return openMP4AAC(ctx, input)
	case audioFileMatroska:
		input = matroskaFileReadWindow(ctx, input, reader)
		return openMatroskaAudio(ctx, input)
	default:
		if fallback != nil {
			return fallback(ctx, input)
		}
		return nil, ErrUnsupportedFormat
	}
}

func registeredFile(registered func(string) bool, header audioFileHeader) bool {
	if registered == nil {
		return true
	}
	switch header.kind {
	case audioFileFLAC:
		return registered("FLAC")
	case audioFileWAV:
		return registered("WAVE")
	case audioFileMP3:
		return registered("MP3")
	case audioFileAIFF, audioFileAIFC:
		return registered("AIFF")
	case audioFileADTS:
		return registered("AAC")
	case audioFileMatroska:
		return registered("Matroska")
	case audioFileMP4:
		switch header.format.Codec {
		case CodecALAC:
			return registered("ALAC")
		case CodecAAC:
			return registered("AAC")
		default:
			return registered("AAC") || registered("ALAC")
		}
	default:
		return false
	}
}

func openSequentialBlocks(ctx context.Context, r io.Reader, fallback Fallback) (BlockDecoder, error) {
	stream := bufio.NewReaderSize(probeReader{ctx: ctx, reader: r}, maxMP3Probe)
	prefix, err := stream.Peek(12)
	if err != nil && (!errors.Is(err, io.EOF) || len(prefix) < 4) {
		if len(prefix) != 0 && errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	switch {
	case string(prefix[:4]) == "FORM", string(prefix[:4]) == "\x1a\x45\xdf\xa3", mp4.Sniff(prefix):
		return nil, ErrSeekRequired
	case string(prefix[:4]) == "fLaC", wave.Sniff(prefix):
		return openNativeBlocks(ctx, stream)
	}
	tagged := string(prefix[:3]) == "ID3"
	offset := int64(0)
	if tagged {
		var ok bool
		offset, ok = mp3.ID3v2Size(prefix)
		if !ok || offset > maxMP3Probe-7 {
			return nil, ErrUnsupportedFormat
		}
	}
	header, peekErr := stream.Peek(int(offset) + 7)
	if peekErr == nil {
		if rate, _ := adtsFrame(header[offset:]); rate != 0 {
			if _, err := stream.Discard(int(offset)); err != nil {
				return nil, err
			}
			return openADTS(ctx, stream)
		}
	}
	if length, _ := mp3.FrameFormat(prefix); !tagged && length == 0 && fallback != nil {
		return fallback(ctx, stream)
	}
	return openNativeBlocks(ctx, stream)
}

func openNativeBlocks(ctx context.Context, source io.Reader) (BlockDecoder, error) {
	decoder, err := openNative(ctx, source)
	if err != nil {
		return nil, err
	}
	if wave, ok := decoder.(*wave.Decoder); ok {
		return waveBlocks(wave), nil
	}
	return decoder, nil
}

func waveBlocks(decoder *wave.Decoder) BlockDecoder {
	if decoder.CanSeek() {
		return decoder
	}
	return struct {
		BlockDecoder
		FrameCounter
	}{decoder, decoder}
}

type contextReaderAt struct {
	context.Context
	io.ReaderAt
}

func (r contextReaderAt) ReadAt(data []byte, offset int64) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.ReaderAt.ReadAt(data, offset)
}
