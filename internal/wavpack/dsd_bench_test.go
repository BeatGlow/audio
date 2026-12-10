package wavpack

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func BenchmarkDecodeDSD(b *testing.B) {
	for _, fixture := range []struct {
		name, path string
		bytes      int64
	}{
		{name: "fast-dense", path: "../../testdata/wavpack-dsd-dense-stereo.wv", bytes: 2048 * 2},
		{name: "fast-sparse", path: "../../testdata/stereo-dsd.wv", bytes: 4096 * 2},
		{name: "high-stereo", path: "../../testdata/wavpack-dsd-high-stereo.wv", bytes: 4096 * 2},
		{name: "fast-false-stereo", path: "../../testdata/wavpack-dsd-false-stereo.wv", bytes: 4096 * 2},
		{name: "multichannel", path: "../../testdata/wavpack-dsd-6ch.wv", bytes: 8192 * 6},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			data, err := os.ReadFile(fixture.path)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(fixture.bytes)
			ctx := b.Context()
			for b.Loop() {
				source, err := OpenDSD(ctx, bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				n, readErr := io.Copy(io.Discard, source)
				closeErr := source.Close()
				if readErr != nil || closeErr != nil || n != fixture.bytes {
					b.Fatalf("read %d bytes, want %d (read: %v, close: %v)", n, fixture.bytes, readErr, closeErr)
				}
			}
		})
	}
}
