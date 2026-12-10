package waveform_test

import (
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// sourceFormat reports the codec and signaled sample rate of the first
// stream of r, or zero values when r is not recognized.
func sourceFormat(t testing.TB, r io.Reader) (media.CodecID, int) {
	t.Helper()
	info, err := media.Probe(t.Context(), r)
	if err != nil || len(info.Streams) == 0 {
		return "", 0
	}
	return info.Streams[0].Codec, info.Streams[0].Format.RateHz
}
