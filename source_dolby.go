package audio

import (
	"io"

	"github.com/BeatGlow/audio/codec/dolby/ac3"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	dolbyHeader "github.com/BeatGlow/audio/codec/dolby/header"
	truehdHeader "github.com/BeatGlow/audio/codec/truehd/header"
)

func dolbyStreamHeader(prefix []byte) audioFileHeader {
	if offset, ok := truehdHeader.StreamOffset(prefix); ok {
		return audioFileHeader{kind: audioFileTrueHD, format: sourceFormatHeader{codec: truehdHeader.Identifier}, offset: int64(offset)}
	}
	switch {
	case eac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileEAC3, format: sourceFormatHeader{codec: eac3.Identifier}}
	case ac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileAC3, format: sourceFormatHeader{codec: ac3.Identifier}}
	}
	return audioFileHeader{}
}

func inspectDolbyStream(file io.ReaderAt, detected audioFileHeader) sourceFormatHeader {
	input := io.NewSectionReader(file, detected.offset, truehdHeader.MaxAccessUnitSize)
	if detected.kind == audioFileTrueHD {
		return sourceFormat(truehdHeader.Identifier, truehdHeader.SampleRate(input))
	}
	return sourceFormat(detected.format.codec, dolbyHeader.SampleRate(input))
}
