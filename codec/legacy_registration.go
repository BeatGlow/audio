package codec

import (
	"github.com/BeatGlow/audio"
	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	vorbisstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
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
		audio.Register(audio.Registration{Name: name, Probe: audio.PrefixProbe(size, match), OpenDecoder: OpenBackend})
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
	case CodecDSD:
		audio.RegisterInputFormat("SACD", IsSACDImage, OpenSACDBackend)
		match("DSD ")
		register(16, func(p []byte) bool { return len(p) == 16 && string(p[:4]) == "FRM8" && string(p[12:]) == "DSD " })
		register(dsd.WavPackHeaderSize, dsd.IsWavPackDSD)
	case flacstream.Identifier:
		match("fLaC")
		match(oggSignature)
	case CodecAPE:
		register(4, apeSignature)
		audio.RegisterInputFormat(name, isLeadingID3APE, OpenBackend)
	case CodecMP3:
		register(4, func(prefix []byte) bool {
			if len(prefix) < 4 {
				return false
			}
			return string(prefix[:3]) == mp3.ID3Signature || mp3.IsLayerIIIHeader(prefix)
		})

	case CodecAC3, CodecEAC3, CodecTrueHD:
		size := dolbyPrefixSize
		if name == CodecTrueHD {
			size = trueHDPrefixSize
		}
		register(size, func(prefix []byte) bool {
			return dolbyStreamHeader(prefix).format.Codec == name
		})
	case CodecAAC:
		register(12, func(prefix []byte) bool {
			return len(prefix) >= 7 && (string(prefix[:3]) == "ID3" ||
				prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0 || mp4.Sniff(prefix))
		})
	case opusstream.Identifier:
		match(oggSignature)
		register(12, mp4.Sniff)
	case CodecWMA:
		match(asfHeaderGUID)
	case vorbisstream.Identifier:
		match(oggSignature)
	case CodecALAC:
		register(12, mp4.Sniff)
	case "Matroska":
		match("\x1a\x45\xdf\xa3")
	default:
		panic("codec: unknown built-in format " + name)
	}
}
