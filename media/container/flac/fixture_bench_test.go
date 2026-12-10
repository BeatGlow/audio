package flac_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// BenchmarkFLACDecode decodes the native FLAC inputs from PR #77 through
// media.NewReader. Set BEATGLOW_FLAC_BENCH_DIR to the directory that holds
// them. The names and frame counts match the codec benchmark of the same
// name at 919fa4a, so benchstat can compare the two decoders.
func BenchmarkFLACDecode(b *testing.B) {
	dir := os.Getenv("BEATGLOW_FLAC_BENCH_DIR")
	if dir == "" {
		b.Skip("BEATGLOW_FLAC_BENCH_DIR is not set")
	}
	fixtures := []struct {
		file   string
		frames int
	}{
		{file: "native16.flac", frames: 136832},
		{file: "native24.flac", frames: 136832},
		{file: "native32.flac", frames: 136832},
		{file: "fixed32.flac", frames: 136832},
		{file: "verbatim32.flac", frames: 96000},
	}
	for _, f := range fixtures {
		b.Run(f.file, func(b *testing.B) {
			raw, err := os.ReadFile(filepath.Join(dir, f.file))
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			var dst audio.Buffer[int32]
			for b.Loop() {
				r, err := media.NewReader[int32](b.Context(), bytes.NewReader(raw))
				if err != nil {
					b.Fatal(err)
				}
				if dst == nil {
					dst = audio.NewBuffer[int32](len(r.PCMFormat().Layout), 4096)
				}
				frames := 0
				for {
					n, err := r.ReadFrames(dst)
					frames += n
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				if err := r.Close(); err != nil {
					b.Fatal(err)
				}
				if frames != f.frames {
					b.Fatalf("decoded %d frames, want %d", frames, f.frames)
				}
			}
		})
	}
}
