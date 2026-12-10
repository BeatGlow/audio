package audio

import "errors"

// ErrUnsupportedSampleRate means a source cannot provide the requested rate.
var ErrUnsupportedSampleRate = errors.New("audio: unsupported sample rate")

// ErrInvalidTrack means that a requested track number is invalid or absent.
var ErrInvalidTrack = errors.New("audio: invalid track")
