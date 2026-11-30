package mp4_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/internal/alac/mp4"
)

func TestWriterIndexesPacketsAcrossLargeSampleTables(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "many-packets.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	writer, err := mp4.StartWriter(file, 0)
	if err != nil {
		t.Fatal(err)
	}
	const packets = 10003
	var payload [13]byte
	for i := range packets {
		binary.BigEndian.PutUint32(payload[:], uint32(i))
		if err := writer.WritePacket(payload[:4+i%10]); err != nil {
			t.Fatal(err)
		}
	}
	desc := mp4.AudioDescription{
		Rate:            48000,
		Channels:        2,
		Depth:           16,
		Cookie:          make([]byte, 24),
		FramesPerPacket: 4096,
	}
	if err := writer.Finish(desc, nil); err != nil {
		t.Fatal(err)
	}
	_, samples, err := mp4.FindALACTrack(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != packets {
		t.Fatalf("read %d packets, want %d", len(samples), packets)
	}
	var actual [13]byte
	for i, sample := range samples {
		size := 4 + i%10
		if sample.Size != uint32(size) {
			t.Fatalf("packet %d has size %d, want %d", i, sample.Size, size)
		}
		if _, err := file.ReadAt(actual[:size], int64(sample.Offset)); err != nil {
			t.Fatal(err)
		}
		binary.BigEndian.PutUint32(payload[:], uint32(i))
		if !bytes.Equal(actual[:size], payload[:size]) {
			t.Fatalf("packet %d has wrong data: %x", i, actual[:size])
		}
	}
}
