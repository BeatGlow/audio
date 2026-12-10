package m4a_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/internal/m4a"
)

func TestWriterIndexesPacketsAcrossLargeSampleTables(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "many-packets.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	writer, err := m4a.StartWriter(file, 0)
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
	desc := m4a.AudioDescription{
		Rate:            48000,
		Channels:        2,
		Depth:           16,
		Cookie:          make([]byte, 24),
		FramesPerPacket: 4096,
	}
	if err := writer.Finish(desc, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	reader, err := m4a.NewReader(file, m4a.WithAudioTrack(0))
	if err != nil {
		t.Fatal(err)
	}
	var actual [13]byte
	for i := range packets {
		n, err := reader.ReadFrameInto(actual[:])
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		size := 4 + i%10
		binary.BigEndian.PutUint32(payload[:], uint32(i))
		if n != size || !bytes.Equal(actual[:n], payload[:size]) {
			t.Fatalf("packet %d is %x, want %x", i, actual[:n], payload[:size])
		}
	}
}
