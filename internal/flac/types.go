// Package flac implements the frame decoder used by the native FLAC codec.
package flac

import "errors"

var (
	ErrCRCMismatch      = errors.New("FLAC: CRC mismatch")
	ErrSampleOutOfRange = errors.New("FLAC: decoded sample outside the frame bit depth")
)
