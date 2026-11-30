package codec_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
)

func BenchmarkFLACDecode(b *testing.B) {
	type fixture struct {
		file   string
		frames int
		seek   bool
	}
	dir := os.Getenv("BEATGLOW_FLAC_BENCH_DIR")
	fixtures := []fixture{
		{file: "mono-levels-16000.flac", frames: 16384},
		{file: "flac-stereo-24.oga", frames: 13980},
	}
	if dir == "" {
		dir = "../testdata"
	} else {
		fixtures = []fixture{
			{file: "native16.flac", frames: 136832},
			{file: "native24.flac", frames: 136832},
			{file: "native32.flac", frames: 136832},
			{file: "native51.flac", frames: 135360},
			{file: "ogg24.oga", frames: 136832},
			{file: "matroska24.mka", frames: 136832, seek: true},
			{file: "verbatim32.flac", frames: 96000},
		}
	}
	for _, f := range fixtures {
		b.Run(f.file, func(b *testing.B) {
			raw, err := os.ReadFile(filepath.Join(dir, f.file))
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			for b.Loop() {
				var input io.Reader = bytes.NewBuffer(raw)
				if f.seek {
					input = bytes.NewReader(raw)
				}
				decoder, err := audio.NewDecoder[int32](b.Context(), input)
				if err != nil {
					b.Fatal(err)
				}
				frames := 0
				for {
					block, err := decoder.NextBlock()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
					frames += block.Frames()
				}
				if err := decoder.Close(); err != nil {
					b.Fatal(err)
				}
				if frames != f.frames {
					b.Fatalf("decoded %d frames, want %d", frames, f.frames)
				}
			}
		})
	}
}
