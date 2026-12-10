package media

import (
	"io"

	"github.com/BeatGlow/audio"
)

// DSDFormat describes a packed one-bit stream. RateHz and SampleCount count
// individual bits per channel. Each group of bytes carries one byte per
// channel in Layout order, with the earliest bit in the most significant bit.
type DSDFormat struct {
	RateHz      int
	Layout      audio.Layout
	SampleCount int64
}

// DSDSource reads packed, channel-interleaved DSD. Samples after SampleCount
// in a final partial byte are padding. Close releases the source's resources.
// Serialize calls. A source may additionally implement [io.Seeker] over its
// packed bytes.
type DSDSource interface {
	io.ReadCloser
	DSDFormat() DSDFormat
}
