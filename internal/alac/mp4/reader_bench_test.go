package mp4_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	"github.com/BeatGlow/audio/internal/alac/mp4"
)

func BenchmarkMP4FindALACTrack(b *testing.B) {
	fixture, err := os.ReadFile("../../../testdata/alac-multi-packet.m4a")
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{name: "fixture", data: fixture},
		{name: "long-single-chunk", data: benchmarkMP4Index(32768, 32768)},
		{name: "long-many-chunks", data: benchmarkMP4Index(32768, 8)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			reader := bytes.NewReader(tc.data)
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := mp4.FindALACTrack(ctx, reader); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// The index benchmark uses dummy packet bytes. FindALACTrack does not decode
// packets, and the sample size and chunk tables have the same shape as a long track.
func benchmarkMP4Index(count, samplesPerChunk int) []byte {
	const packetSize = 16
	words := func(values ...uint32) []byte {
		var data []byte
		for _, value := range values {
			data = binary.BigEndian.AppendUint32(data, value)
		}
		return data
	}
	chunks := count / samplesPerChunk
	sizes := words(0, 0, uint32(count))
	offsets := words(0, uint32(chunks))
	for range count {
		sizes = binary.BigEndian.AppendUint32(sizes, packetSize)
	}
	for i := range chunks {
		offsets = binary.BigEndian.AppendUint32(offsets, uint32(8+i*samplesPerChunk*packetSize))
	}
	box := mp4.AppendBox
	data := box(nil, "mdat", make([]byte, count*packetSize))
	config := box(nil, "alac", make([]byte, 28))
	entry := box(nil, "alac", make([]byte, 28), config)
	table := box(nil, "stbl",
		box(nil, "stsd", words(0, 1), entry),
		box(nil, "stsz", sizes),
		box(nil, "stco", offsets),
		box(nil, "stsc", words(0, 1, 1, uint32(samplesPerChunk), 1)),
	)
	return box(data, "moov", box(nil, "trak", box(nil, "mdia", box(nil, "minf", table))))
}
