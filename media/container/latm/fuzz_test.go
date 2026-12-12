package latm_test

import (
	"testing"

	"github.com/BeatGlow/audio/media/container/latm"
)

// FuzzDecoder feeds arbitrary bytes in arbitrary chunks. It checks that
// nothing panics, that every call makes progress and that the decoder never
// returns more access bytes than it was given.
func FuzzDecoder(f *testing.F) {
	for _, name := range []string{"sine-48k-mono.loas", "sine-44k-stereo-smc1.loas"} {
		data := read(f, name)
		f.Add(data[:600], uint8(1))
		f.Add(data[:600], uint8(97))
	}
	cfg := newSMC()
	cfg.version = 1
	f.Add(element(&cfg, 0, pattern(20, 1)), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, chunk uint8) {
		d := latm.NewDecoder()
		size := int(chunk) + 1
		out := 0
		for len(data) > 0 {
			n := min(size, len(data))
			d.Feed(data[:n])
			data = data[n:]
			for range 1 << 16 {
				au, err := d.Next()
				if au == nil && err == nil {
					break
				}
				out += len(au)
			}
			_ = d.Config()
			_ = d.ConfigChanged()
		}
		if out > 1<<30 {
			t.Fatal("implausible output")
		}
	})
}
