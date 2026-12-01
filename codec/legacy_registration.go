package codec

import (
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	alacstream "github.com/BeatGlow/audio/codec/alac/bitstream"
	apestream "github.com/BeatGlow/audio/codec/ape/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/ac3"
	dolbystream "github.com/BeatGlow/audio/codec/dolby/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	dsdstream "github.com/BeatGlow/audio/codec/dsd/bitstream"
	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	mp3stream "github.com/BeatGlow/audio/codec/mp3/bitstream"
	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	truehdstream "github.com/BeatGlow/audio/codec/truehd/bitstream"
	vorbisstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
	"github.com/BeatGlow/audio/codec/wma/asf"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/truehd"
)

// The name-based adapter exists for v1 callers. Built-ins register from their
// own packages.
// RegisterBuiltinFormat installs a built-in file codec. Applications enable
// these codecs by importing their format packages. A name with no built-in
// codec panics.
//
// Deprecated: Import the codec's registration package or use [audio.Register].
func RegisterBuiltinFormat(name string) {
	register := func(size int, match func([]byte) bool) {
		audio.Register(audio.Registration{
			Name:        name,
			Probe:       audio.PrefixProbe(size, match),
			OpenDecoder: OpenBackend,
		})
	}
	match := func(magic string) {
		register(len(magic), func(prefix []byte) bool { return string(prefix) == magic })
	}
	switch name {
	case "WAVE":
		register(12, iffchunks.Sniff)
	case "AIFF":
		register(12, func(p []byte) bool { return len(p) == 12 && string(p[:4]) == "FORM" && string(p[8:]) == "AIFF" })
		register(12, func(p []byte) bool { return len(p) == 12 && string(p[:4]) == "FORM" && string(p[8:]) == "AIFC" })
	case dsdstream.Identifier:
		audio.RegisterInputFormat(dsdstream.SACDFormat, dsdstream.IsSACDImage, dsdstream.OpenSACDBackend)
		match(dsdstream.DSFSignature)
		register(dsdstream.DSDIFFPrefixSize, dsdstream.MatchDSDIFF)
		register(dsd.WavPackHeaderSize, dsd.IsWavPackDSD)
	case flacstream.Identifier:
		match("fLaC")
		match(oggSignature)
	case apestream.Identifier:
		register(4, apestream.MatchPrefix)
		audio.RegisterInputFormat(name, isLeadingID3APE, OpenBackend)
	case mp3stream.Identifier:
		register(4, func(prefix []byte) bool {
			if len(prefix) < 4 {
				return false
			}
			return string(prefix[:3]) == mp3.ID3Signature || mp3.IsLayerIIIHeader(prefix)
		})

	case ac3.Identifier:
		register(dolbystream.PrefixSize, ac3.MatchPrefix)
	case eac3.Identifier:
		register(dolbystream.PrefixSize, eac3.MatchPrefix)
	case truehdstream.Identifier:
		register(truehd.StreamPrefixSize, truehd.MatchPrefix)
	case adts.Identifier:
		register(12, func(prefix []byte) bool {
			return len(prefix) >= 7 && (string(prefix[:3]) == "ID3" ||
				prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0 || mp4.Sniff(prefix))
		})
	case opusstream.Identifier:
		match(oggSignature)
		register(12, mp4.Sniff)
	case asf.Identifier:
		match(asf.Signature)
	case vorbisstream.Identifier:
		match(oggSignature)
	case alacstream.Identifier:
		register(12, mp4.Sniff)
	case matroskastream.Format:
		match(matroskastream.Signature)
	default:
		panic("codec: unknown built-in format " + name)
	}
}

// isLeadingID3APE preserves the direct legacy registration's precedence.
func isLeadingID3APE(source io.Reader) bool {
	seeker, ok := source.(io.ReadSeeker)
	if !ok {
		return false
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil || start < 0 {
		return false
	}
	reader, ok := source.(io.ReaderAt)
	if !ok {
		defer func() { _, _ = seeker.Seek(start, io.SeekStart) }()
		reader = seekerAt{seeker}
	}
	_, ok = apestream.PayloadAfterID3(io.NewSectionReader(reader, start, math.MaxInt64-start), math.MaxInt64-start)
	return ok
}
