package aac_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/all"
)

// BenchmarkDecode decodes AAC-LC and HE-AAC from Matroska to float32 through
// media.NewReader.
func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"matroska-aac-lc-stereo.mka", "matroska-aac-he-v1-stereo.mka"} {
		data := readFile(b, name)
		b.Run(name+"/new", func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				d, err := media.NewReader[float32](b.Context(), bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				for {
					if _, err := d.NextBlock(); err != nil {
						if err != io.EOF {
							b.Fatal(err)
						}
						break
					}
				}
				_ = d.Close()
			}
		})
	}
}
