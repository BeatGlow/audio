package codec

import (
	"bufio"
	"context"
	"errors"
	"io"

	aacstream "github.com/BeatGlow/audio/codec/aac/bitstream"

	"github.com/BeatGlow/audio/codec/aac/adts"
	mp3stream "github.com/BeatGlow/audio/codec/mp3/bitstream"

	apestream "github.com/BeatGlow/audio/codec/ape/bitstream"

	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"

	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	vorbisstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/mp3"
)

// errPacketLimit also covers bounded container indexes and metadata.
var errPacketLimit = errors.New("audio exceeds the compressed packet limit")

const oggSignature = ogg.Signature // Used by the v1 adapter until its removal.

// nativeBlockDecoder pulls native PCM synchronously, on one goroutine at a time.
type nativeBlockDecoder interface {
	PCMFormat() audio.Format

	// Close releases decoder resources. The input remains caller-owned.
	Close() error
}

type nativeBlockReader interface {
	NextBlock() (any, error)
}

func readNativeBlock(d nativeBlockDecoder) (any, error) {
	switch d := d.(type) {
	case interface {
		NextBlock() (audio.Buffer[int32], error)
	}:
		return d.NextBlock()
	case interface {
		NextBlock() (audio.Buffer[float32], error)
	}:
		return d.NextBlock()
	case nativeBlockReader:
		return d.NextBlock()
	default:
		return nil, audio.ErrUnsupportedFormat
	}
}

func blockFrames(block any) int {
	if block, ok := block.(interface{ Frames() int }); ok {
		return block.Frames()
	}
	return 0
}

// openNativeFile opens a built-in codec at the reader's current position.
// AIFF, ASF, MP4, and Matroska require a seekable reader. The caller owns r.
func openNativeFile(ctx context.Context, r io.Reader) (nativeBlockDecoder, error) {
	decoder, _, err := openWithFallback(ctx, r, nil, metadataOptions{})
	return decoder, err
}

// fallback opens additional formats from the beginning of unrecognized input.
type fallback func(context.Context, io.Reader) (nativeBlockDecoder, error)

func openWithFallback(ctx context.Context, r io.Reader, fallback fallback, opts metadataOptions) (nativeBlockDecoder, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if r == nil {
		return nil, "", audio.ErrUnsupportedFormat
	}
	if source, ok := r.(io.ReadSeeker); ok {
		start, err := source.Seek(0, io.SeekCurrent)
		if err == nil {
			return openSeekableBlocks(ctx, source, start, fallback, opts)
		}
		// Pipes can implement Seek while rejecting it.
	}
	decoder, err := openSequentialBlocks(ctx, r, fallback)
	return decoder, "", err
}

func openSeekableBlocks(ctx context.Context, source io.ReadSeeker, start int64, fallback fallback, opts metadataOptions) (nativeBlockDecoder, string, error) {
	end, err := source.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, "", err
	}
	if _, err := source.Seek(start, io.SeekStart); err != nil {
		return nil, "", err
	}
	if start < 0 || end < start {
		return nil, "", io.ErrUnexpectedEOF
	}
	reader, ok := source.(io.ReaderAt)
	if !ok {
		reader = seekerAt{source}
	}
	input := io.NewSectionReader(contextReaderAt{
		ctx,
		reader,
	}, start, end-start)
	header, err := detectAudioFile(input, input.Size())
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, "", ctxErr
	}
	if err != nil {
		return nil, "", err
	}
	format := header.formatName()
	if !registeredFile(opts.registered, header) {
		return nil, format, audio.ErrUnsupportedFormat
	}
	switch header.kind {
	case audioFileDSF, audioFileDFF:
		decoder, err := openDSDFile(ctx, input, header.kind, opts.sampleRate)
		return decoder, format, err
	case audioFileWavPackDSD:
		source, err := openWavPackDSD(ctx, input)
		if err != nil {
			return nil, format, err
		}
		decoder, err := openDSDPCM(ctx, source, opts.sampleRate)
		return decoder, format, err
	case audioFileWAV:
		decoder, err := wave.Open(ctx, input)
		if err != nil {
			return nil, format, err
		}
		return waveBlocks(decoder), format, nil
	case audioFileFLAC, audioFileMP3:
		decoder, err := openNativeBlocks(ctx, input)
		return decoder, format, err
	case audioFileAPE:
		decoder, err := apestream.Open(ctx, io.NewSectionReader(input, header.offset, input.Size()-header.offset))
		return decoder, format, err
	case audioFileASF:
		decoder, err := openASFWMA(ctx, input)
		return decoder, format, err
	case audioFileOgg:
		return oggdecode.Open(ctx, input, opts.registered)
	case audioFileAIFF, audioFileAIFC:
		decoder, err := aiff.Open(ctx, input, header.kind == audioFileAIFC)
		if err != nil {
			return nil, format, err
		}
		return decoder, format, nil

	case audioFileAC3, audioFileEAC3, audioFileTrueHD:
		decoder, err := openDolbyStream(ctx, input, header)
		return decoder, format, err
	case audioFileADTS:
		decoder, err := aacstream.OpenADTS(ctx, io.NewSectionReader(input, header.offset, input.Size()-header.offset))
		if err != nil {
			return nil, format, err
		}
		return decoder, format, nil
	case audioFileMP4:
		if header.format.Codec == opusstream.Identifier {
			decoder, err := openMP4Opus(ctx, input)
			return decoder, "MP4/Opus", err
		}
		if header.format.Codec != adts.Identifier && (opts.registered == nil || opts.registered(CodecALAC)) {
			decoder, err := openALAC(ctx, input)
			if err == nil {
				return decoder, "MP4/ALAC", nil
			}
			if !errors.Is(err, audio.ErrUnsupportedFormat) || header.format.Codec == CodecALAC {
				return nil, "MP4/ALAC", err
			}
		}
		if opts.registered != nil && !opts.registered(adts.Identifier) {
			if header.format.Codec == "" && opts.registered(opusstream.Identifier) {
				decoder, err := openMP4Opus(ctx, input)
				return decoder, "MP4/Opus", err
			}
			return nil, format, audio.ErrUnsupportedFormat
		}
		decoder, err := aacstream.OpenMP4(ctx, input)
		if err != nil && header.format.Codec == "" && (opts.registered == nil || opts.registered(opusstream.Identifier)) &&
			errors.Is(err, m4a.ErrUnsupported) {
			decoder, opusErr := openMP4Opus(ctx, input)
			if !errors.Is(opusErr, audio.ErrUnsupportedFormat) {
				return decoder, "MP4/Opus", opusErr
			}
		}
		if err != nil {
			return nil, "MP4/AAC", err
		}
		return decoder, "MP4/AAC", nil
	case audioFileMatroska:
		input = matroskaFileReadWindow(ctx, input, reader)
		return openMatroskaAudio(ctx, input, opts.matroskaPacketLimit)
	default:
		if fallback != nil {
			decoder, err := fallback(ctx, input)
			return decoder, "", err
		}
		return nil, "", audio.ErrUnsupportedFormat
	}
}

func registeredFile(registered func(string) bool, header audioFileHeader) bool {
	if registered == nil {
		return true
	}

	switch header.kind {
	case audioFileAC3, audioFileEAC3, audioFileTrueHD:
		return registered(header.format.Codec)
	case audioFileDSF, audioFileDFF, audioFileWavPackDSD:
		return registered(CodecDSD)
	case audioFileFLAC:
		return registered(flacstream.Identifier)
	case audioFileAPE:
		return registered(apestream.Identifier)
	case audioFileWAV:
		return registered("WAVE")
	case audioFileMP3:
		return registered(mp3stream.Identifier)
	case audioFileAIFF, audioFileAIFC:
		return registered("AIFF")
	case audioFileADTS:
		return registered(adts.Identifier)
	case audioFileMatroska:
		return registered("Matroska")
	case audioFileASF:
		return registered(CodecWMA)
	case audioFileOgg:
		return registered(vorbisstream.Identifier) || registered(opusstream.Identifier) || registered(flacstream.Identifier)
	case audioFileMP4:
		switch header.format.Codec {
		case CodecALAC:
			return registered(CodecALAC)
		case adts.Identifier:
			return registered(adts.Identifier)
		case opusstream.Identifier:
			return registered(opusstream.Identifier)
		default:
			return registered(adts.Identifier) || registered(CodecALAC) || registered(opusstream.Identifier)
		}
	default:
		return false
	}
}

func openSequentialBlocks(ctx context.Context, r io.Reader, fallback fallback) (nativeBlockDecoder, error) {
	stream := bufio.NewReaderSize(probeReader{
		ctx:    ctx,
		reader: r,
	}, maxMP3Probe)
	prefix, err := stream.Peek(len(asfHeaderGUID))
	if err != nil && (!errors.Is(err, io.EOF) || len(prefix) < 4) {
		if len(prefix) != 0 && errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	switch {
	case string(prefix[:4]) == "DSD ", string(prefix[:4]) == "FRM8":
		kind, err := dsdStreamKind(stream, prefix)
		if err != nil {
			return nil, err
		}
		return openDSDStream(ctx, stream, kind, 0)
	case apestream.MatchPrefix(prefix), string(prefix[:4]) == "FORM", string(prefix[:4]) == "\x1a\x45\xdf\xa3", mp4.Sniff(prefix), string(prefix) == asfHeaderGUID:
		return nil, audio.ErrSeekRequired
	case string(prefix[:4]) == ogg.Signature:
		decoder, _, err := oggdecode.Open(ctx, stream, nil)
		return decoder, err
	case string(prefix[:4]) == "fLaC", wave.Sniff(prefix):
		return openNativeBlocks(ctx, stream)
	}

	if header, err := peekDolbyStream(stream, prefix); err != nil {
		return nil, err
	} else if header.kind != audioFileUnknown {
		return openDolbyStream(ctx, stream, header)
	}
	tagged := string(prefix[:3]) == "ID3"
	offset := int64(0)
	if tagged {
		var ok bool
		offset, ok = mp3.ID3v2Size(prefix)
		if !ok || offset > maxMP3Probe-7 {
			return nil, audio.ErrUnsupportedFormat
		}
	}
	header, peekErr := stream.Peek(int(offset) + 7)
	if peekErr == nil {
		if rate, _ := adtsFrame(header[offset:]); rate != 0 {
			if _, err := stream.Discard(int(offset)); err != nil {
				return nil, err
			}
			return aacstream.OpenADTS(ctx, stream)
		}
	}
	if !tagged && !mp3.IsLayerIIIHeader(prefix) && fallback != nil {
		return fallback(ctx, stream)
	}
	return openNativeBlocks(ctx, stream)
}

func openNativeBlocks(ctx context.Context, source io.Reader) (nativeBlockDecoder, error) {
	decoder, err := openNative(ctx, source)
	if err != nil {
		return nil, err
	}
	if wave, ok := decoder.(*wave.Decoder); ok {
		return waveBlocks(wave), nil
	}
	return decoder, nil
}

func waveBlocks(decoder *wave.Decoder) nativeBlockDecoder {
	if decoder.CanSeek() {
		return decoder
	}
	return struct {
		nativeBlockDecoder
		nativeBlockReader
		audio.FrameCounter
	}{
		decoder,
		decoder,
		decoder,
	}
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
