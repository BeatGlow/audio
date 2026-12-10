// Package flac decodes FLAC frames.
package flac

import "github.com/BeatGlow/audio/media"

var (
	ErrCRCMismatch      = media.Corruptf("FLAC: CRC mismatch")
	ErrSampleOutOfRange = media.Corruptf("FLAC: decoded sample outside the frame bit depth")
)
