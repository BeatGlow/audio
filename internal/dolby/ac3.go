package dolby

import (
	"errors"
)

var (
	// ErrBufferTooSmall is returned by Decode for room for less than the
	// frames of the data.
	ErrBufferTooSmall = errors.New("ac3: buffer too small")
)

const (
	// BlockLength is the samples per channel of an audio block.
	BlockLength = 256

	// FrameLength is the samples per channel of an AC-3 syncframe, its six
	// audio blocks, and so of an MP4 sample of AC-3.
	FrameLength = 6 * BlockLength

	// MaxChannels is the stride of the core PCM scratch buffer.
	MaxChannels = 6
)

// Speaker lanes in the interleaved core scratch buffer.
const (
	Left = iota
	Right
	Center
	LFE
	LeftSurround
	RightSurround
)
