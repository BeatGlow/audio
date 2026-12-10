package sequencer_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Each benchmark loads one module and renders it to the end at 48 kHz.
var benchModules = []struct{ name, path string }{
	{"MOD", "internal/test/sequencer/module-replay/testdata/ode-to-joy.mod"},
	{"XM", "internal/test/sequencer/module-replay/testdata/ode-to-joy.xm"},
	{"S3M", "internal/test/sequencer/module-replay/testdata/ode-to-joy.s3m"},
	{"IT", "internal/test/sequencer/module-replay/testdata/ode-to-joy.it"},
	{"STM", "testdata/arpeggio-224.stm"},
	{"MTM", "testdata/timing.mtm"},
}

func BenchmarkRender(b *testing.B) {
	for _, m := range benchModules {
		data, err := os.ReadFile(filepath.Join(repoRoot, m.path))
		if err != nil {
			b.Fatal(err)
		}
		buf := audio.Buffer[int32]{make([]int32, 4096), make([]int32, 4096)}
		render := func(b *testing.B, src audio.Source[int32]) {
			var frames int
			for {
				n, err := src.ReadFrames(buf)
				frames += n
				if err != nil {
					break
				}
			}
			b.SetBytes(int64(frames) * 4)
		}
		b.Run(m.name, func(b *testing.B) {
			for b.Loop() {
				r, err := media.NewReader[int32](b.Context(), bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				render(b, r)
				_ = r.Close()
			}
		})
	}
}
