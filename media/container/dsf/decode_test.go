package dsf_test

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
)

// dsfFile encodes a short signal with the DSF writer and returns it, with
// the one-bit sample count cut to samples when that is positive.
func dsfFile(t testing.TB, mult, rate, channels, frames int, samples int64) []byte {
	t.Helper()
	var out memFile
	writeNew(t, mult, pcmFormat(rate, channels), signal(channels, frames), &out, false)
	if samples > 0 {
		binary.LittleEndian.PutUint64(out.buf[64:], uint64(samples))
	}
	return out.buf
}

func readAll(t testing.TB, r audio.Source[float64], chunk int) [][]float64 {
	t.Helper()
	n := len(r.PCMFormat().Layout)
	out := make([][]float64, n)
	buf := make(audio.Buffer[float64], n)
	for i := range buf {
		buf[i] = make([]float64, chunk)
	}
	for {
		got, err := r.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:got]...)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("read: %v", err)
			}
			return out
		}
	}
}

func same(a, b [][]float64) bool {
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if math.Float64bits(a[ch][i]) != math.Float64bits(b[ch][i]) {
				return false
			}
		}
	}
	return true
}
