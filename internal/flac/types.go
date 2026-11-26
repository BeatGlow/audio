// Package flac implements the frame decoder used by the native FLAC codec.
package flac

import "errors"

// Signature marks the start of a native FLAC stream.
const Signature = "fLaC"

var (
	ErrUnsupported      = errors.New("FLAC: unsupported or reserved bitstream value")
	ErrCRCMismatch      = errors.New("FLAC: CRC mismatch")
	ErrSampleOutOfRange = errors.New("FLAC: decoded sample outside the frame bit depth")
)

type StreamInfo struct {
	SampleRate int
	Channels   int
	BitDepth   int
}
