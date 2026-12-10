package dolby

import "github.com/BeatGlow/audio/internal/bits"

// bitReader reads the bits of a syncframe, most significant first. A read
// past the end latches Err, and callers check it where the syntax allows a
// frame to end early.
type bitReader = bits.Reader

// SignExtend interprets the low n bits as a signed two's complement sample.
func SignExtend(v, n int) int {
	return int(int32(v) << (32 - n) >> (32 - n))
}
