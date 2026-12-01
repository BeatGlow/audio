package codec

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/ac3"
	dolbystream "github.com/BeatGlow/audio/codec/dolby/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	truehdstream "github.com/BeatGlow/audio/codec/truehd/bitstream"
	"github.com/BeatGlow/audio/internal/truehd"
)

func dolbyStreamHeader(prefix []byte) audioFileHeader {
	if offset, ok := truehd.StreamOffset(prefix); ok {
		return audioFileHeader{kind: audioFileTrueHD, format: SourceFormat{Codec: truehdstream.Identifier}, offset: int64(offset)}
	}
	switch {
	case eac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileEAC3, format: SourceFormat{Codec: eac3.Identifier}}
	case ac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileAC3, format: SourceFormat{Codec: ac3.Identifier}}
	}
	return audioFileHeader{}
}

func peekDolbyStream(input *bufio.Reader, prefix []byte) (audioFileHeader, error) {
	if binary.BigEndian.Uint16(prefix) == truehd.TimestampSync {
		var err error
		prefix, err = input.Peek(truehd.StreamPrefixSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return audioFileHeader{}, err
		}
	}
	return dolbyStreamHeader(prefix), nil
}

func inspectDolbyStream(file io.ReaderAt, header audioFileHeader) SourceFormat {
	input := io.NewSectionReader(file, header.offset, truehd.MaxAccessUnitSize)
	if header.kind == audioFileTrueHD {
		return sourceFormat(truehdstream.Identifier, truehdstream.SampleRate(input))
	}
	return sourceFormat(header.format.Codec, dolbystream.SampleRate(input))
}

type bufferedNativeDecoder interface {
	nativeBlockDecoder
	BufferedInput() int
}

func openDolbyStream(ctx context.Context, input io.Reader, header audioFileHeader) (bufferedNativeDecoder, error) {
	switch header.kind {
	case audioFileTrueHD:
		return truehdstream.Open(ctx, input)
	case audioFileAC3, audioFileEAC3:
		return dolbystream.Open(ctx, input, header.kind == audioFileEAC3)
	default:
		return nil, audio.ErrUnsupportedFormat
	}
}
