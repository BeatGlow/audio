package audio

import (
	"io"

	"github.com/BeatGlow/audio/codec"
)

// SourceFormat describes the codec and sample rate found in an audio header.
type SourceFormat codec.SourceFormat

const (
	// CodecFLAC is Free Lossless Audio Codec.
	CodecFLAC = codec.CodecFLAC
	// CodecPCM is uncompressed pulse-code modulation.
	CodecPCM = codec.CodecPCM
	// CodecMP3 is MPEG Audio Layer III.
	CodecMP3 = codec.CodecMP3
	// CodecAAC is Advanced Audio Coding.
	CodecAAC = codec.CodecAAC
	// CodecALAC is the Apple Lossless Audio Codec.
	CodecALAC = codec.CodecALAC
)

// ReadSourceFormat reads audio headers without decoding samples or closing r.
// It restores a seekable reader's position and otherwise consumes up to 64 KiB.
func ReadSourceFormat(r io.Reader) SourceFormat { return SourceFormat(codec.ReadSourceFormat(r)) }
