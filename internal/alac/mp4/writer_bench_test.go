package mp4_test

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/internal/alac/mp4"
)

// BenchmarkWriter measures container output using already-compressed packets.
func BenchmarkWriter(b *testing.B) {
	for _, tc := range []struct {
		name    string
		fixture string
		repeats int
		file    bool
	}{
		{name: "index-stereo16", fixture: "alac-compressed-16-131072.bin", repeats: 1},
		{name: "index-stereo24-30s", fixture: "alac-compressed-24-131072.bin", repeats: 11},
		{name: "index-stereo24-hour", fixture: "alac-compressed-24-131072.bin", repeats: 1320},
		{name: "file-stereo24", fixture: "alac-compressed-24-131072.bin", repeats: 1, file: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			desc, packets := writerFixture(b, tc.fixture)
			var dst io.WriteSeeker = discardSeeker{}
			if tc.file {
				file, err := os.Create(filepath.Join(b.TempDir(), "output.m4a"))
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = file.Close() })
				dst = file
				var bytes int64
				for _, packet := range packets {
					bytes += int64(len(packet))
				}
				b.SetBytes(bytes)
			}

			b.ReportAllocs()
			for b.Loop() {
				if _, err := dst.Seek(0, io.SeekStart); err != nil {
					b.Fatal(err)
				}
				w, err := mp4.StartWriter(dst, 0)
				if err != nil {
					b.Fatal(err)
				}
				for range tc.repeats {
					for _, packet := range packets {
						if err := w.WritePacket(packet); err != nil {
							b.Fatal(err)
						}
					}
				}
				if err := w.Finish(desc, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type discardSeeker struct{}

func (discardSeeker) Write(p []byte) (int, error) { return len(p), nil }

func (discardSeeker) Seek(offset int64, _ int) (int64, error) { return offset, nil }

func writerFixture(b *testing.B, name string) (mp4.AudioDescription, [][]byte) {
	b.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", name))
	if err != nil {
		b.Fatal(err)
	}
	if len(data) < 24 {
		b.Fatal("fixture is missing its ALAC cookie")
	}
	cookie := data[:24]
	desc := mp4.AudioDescription{
		Rate:            binary.BigEndian.Uint32(cookie[20:]),
		Channels:        uint16(cookie[9]),
		Depth:           uint16(cookie[5]),
		Cookie:          cookie,
		FramesPerPacket: binary.BigEndian.Uint32(cookie[:4]),
	}
	var packets [][]byte
	for data = data[24:]; len(data) != 0; {
		if len(data) < 4 {
			b.Fatal("fixture is missing its ALAC packet size")
		}
		size := binary.BigEndian.Uint32(data)
		data = data[4:]
		if size == 0 || size > uint32(len(data)) {
			b.Fatal("fixture has an invalid ALAC packet size")
		}
		packets = append(packets, data[:size])
		data = data[size:]
	}
	return desc, packets
}
