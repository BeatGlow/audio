package heaac_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
)

// BenchmarkDecodeHEAAC measures playback decoding on the same fixtures used
// by the independent PCM checks in waveform.
func BenchmarkDecodeHEAAC(b *testing.B) {
	for _, name := range []string{"he-v1-stereo", "he-v1-downsampled", "he-v2-edited"} {
		b.Run(name, func(b *testing.B) {
			data, err := os.ReadFile("../../testdata/mp4-aac-" + name + ".m4a")
			if err != nil {
				b.Fatal(err)
			}
			config, packets := readPackets(b, data)
			asc, err := mpeg4audio.ParseASC(config)
			if err != nil {
				b.Fatal(err)
			}
			if asc.AllowsImplicitPS() {
				asc.PS = 1
			}
			var size int64
			for _, packet := range packets {
				size += int64(len(packet))
			}

			b.SetBytes(size)
			b.ReportAllocs()
			for b.Loop() {
				d, err := heaac.NewDecoder(asc)
				if err != nil {
					b.Fatal(err)
				}
				for _, packet := range packets {
					if _, err := d.Decode(packet); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// readPackets returns the codec configuration and the access units of the
// first audio track in an MP4 file.
func readPackets(tb testing.TB, data []byte) ([]byte, [][]byte) {
	tb.Helper()
	rd, err := m4a.NewReader(bytes.NewReader(data), m4a.WithAudioTrack(0))
	if err != nil {
		tb.Fatal(err)
	}
	var packets [][]byte
	buf := make([]byte, 1<<16)
	for {
		n, err := rd.ReadFrameInto(buf)
		if errors.Is(err, io.ErrShortBuffer) {
			buf = make([]byte, n)
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			tb.Fatal(err)
		}
		packets = append(packets, bytes.Clone(buf[:n]))
	}
	return rd.Info().Config, packets
}
