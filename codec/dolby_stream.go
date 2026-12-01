package codec

import (
	"io"

	"github.com/BeatGlow/audio/codec/dolby/ac3"
	dolbyBitstream "github.com/BeatGlow/audio/codec/dolby/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	truehdBitstream "github.com/BeatGlow/audio/codec/truehd/bitstream"
	"github.com/BeatGlow/audio/internal/truehd"
)

func dolbyStreamHeader(prefix []byte) audioFileHeader {
	if offset, ok := truehd.StreamOffset(prefix); ok {
		return audioFileHeader{kind: audioFileTrueHD, format: SourceFormat{Codec: truehdBitstream.Identifier}, offset: int64(offset)}
	}
	switch {
	case eac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileEAC3, format: SourceFormat{Codec: eac3.Identifier}}
	case ac3.MatchPrefix(prefix):
		return audioFileHeader{kind: audioFileAC3, format: SourceFormat{Codec: ac3.Identifier}}
	}
	return audioFileHeader{}
}

func inspectDolbyStream(file io.ReaderAt, header audioFileHeader) SourceFormat {
	input := io.NewSectionReader(file, header.offset, truehd.MaxAccessUnitSize)
	if header.kind == audioFileTrueHD {
		return sourceFormat(truehdBitstream.Identifier, truehdBitstream.SampleRate(input))
	}
	return sourceFormat(header.format.Codec, dolbyBitstream.SampleRate(input))
}
