package audio

import (
	"io"

	"github.com/BeatGlow/audio/internal/audiocodec"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat struct {
	Codec        string
	SampleRateHz int
}

const (
	// CodecFLAC is Free Lossless Audio Codec.
	CodecFLAC = audiocodec.CodecFLAC
	// CodecPCM is uncompressed pulse-code modulation.
	CodecPCM = audiocodec.CodecPCM
	// CodecMP3 is MPEG Audio Layer III.
	CodecMP3 = audiocodec.CodecMP3
	// CodecAAC is Advanced Audio Coding.
	CodecAAC = audiocodec.CodecAAC
	// CodecALAC is the Apple Lossless Audio Codec.
	CodecALAC = audiocodec.CodecALAC
)

// ReadSourceFormat reads audio headers without decoding samples or closing r.
// It restores a seekable reader's position and otherwise consumes up to 64 KiB.
func ReadSourceFormat(r io.Reader) SourceFormat { return SourceFormat(audiocodec.ReadSourceFormat(r)) }
