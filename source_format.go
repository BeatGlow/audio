package audio

import (
	"io"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat struct {
	Codec        string
	SampleRateHz int
}

const (
	// CodecFLAC is Free Lossless Audio Codec.
	CodecFLAC = "FLAC"
	// CodecPCM is uncompressed pulse-code modulation.
	CodecPCM = "PCM"
	// CodecMP3 is MPEG Audio Layer III.
	CodecMP3 = "MP3"
	// CodecAAC is Advanced Audio Coding.
	CodecAAC = "AAC"
	// CodecALAC is the Apple Lossless Audio Codec.
	CodecALAC = "ALAC"
)

// ReadSourceFormat reads audio headers without decoding samples or closing r.
// It restores a seekable reader's position and otherwise consumes up to 64 KiB.
func ReadSourceFormat(r io.Reader) SourceFormat { return readRegisteredSourceFormat(r) }
