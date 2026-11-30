// SPDX-License-Identifier: MIT

// Package m4a demuxes MPEG-4 Audio into access units for the audio decoder.
package m4a

import "errors"

var (
	// ErrCorrupt indicates malformed MP4 metadata or invalid sample extents.
	ErrCorrupt = errors.New("go-m4a: corrupt container")

	// ErrUnsupported indicates an MP4 feature this reader cannot demux.
	ErrUnsupported = errors.New("go-m4a: unsupported container")

	// ErrBoxTooLarge indicates that a box exceeds the configured read limit.
	ErrBoxTooLarge = errors.New("go-m4a: box body exceeds buffer limit")

	// ErrSampleLimit indicates that a track exceeds the decoder's sample budget.
	ErrSampleLimit = errors.New("go-m4a: sample count exceeds limit")

	// ErrOutOfRange indicates that the requested sample or time is outside the track.
	ErrOutOfRange = errors.New("go-m4a: seek position out of range")
)
