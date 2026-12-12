package mpegts_test

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mpegts"
)

// FuzzDemuxer opens and reads whatever it is given. It must not panic, hang or
// return a packet that does not belong to a stream.
func FuzzDemuxer(f *testing.F) {
	for _, name := range []string{"aac.ts", "mp3.ts", "ac3.ts", "eac3.ts", "mp2.ts", "video-aac.ts", "ac3.m2ts", "aac.m2ts"} {
		data := readFile(f, name)
		f.Add(data[:min(len(data), 16<<10)])
		f.Add(data[100:min(len(data), 8<<10)])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, _ = mpegts.Container{}.Probe(ctx, bytes.NewReader(data), int64(len(data)))
		d, err := mpegts.Container{}.NewDemuxer(ctx, media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{})
		if err != nil {
			return
		}
		defer func() { _ = d.Close() }()
		for range 1 << 16 {
			p, err := d.ReadPacket()
			if err != nil {
				if err != io.EOF && len(data) == 0 {
					t.Fatalf("error on empty input: %v", err)
				}
				return
			}
			if p.Stream < 0 || p.Stream >= len(d.Streams()) || p.Data == nil || p.Duration <= 0 {
				t.Fatalf("packet %+v with %d streams", p, len(d.Streams()))
			}
		}
	})
}
