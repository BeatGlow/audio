package codec

import (
	"io"

	"github.com/BeatGlow/audio/codec/dolby/ac3"
	"github.com/BeatGlow/audio/codec/dolby/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	"github.com/BeatGlow/audio/codec/truehd/header"
)

func dolbyStreamHeader(prefix []byte) audioFileHeader {
	if offset, ok := header.StreamOffset(prefix); ok {
		return audioFileHeader{kind: audioFileTrueHD, format: SourceFormat{Codec: header.Identifier}, offset: int64(offset)}
	}
	switch {
	case eac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileEAC3, format: SourceFormat{Codec: eac3.Identifier}}
	case ac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileAC3, format: SourceFormat{Codec: ac3.Identifier}}
	}
	return audioFileHeader{}
}

func inspectDolbyStream(file io.ReaderAt, detected audioFileHeader) SourceFormat {
	input := io.NewSectionReader(file, detected.offset, header.MaxAccessUnitSize)
	if detected.kind == audioFileTrueHD {
		return sourceFormat(header.Identifier, header.SampleRate(input))
	}
	return sourceFormat(detected.format.Codec, bitstream.SampleRate(input))
}
