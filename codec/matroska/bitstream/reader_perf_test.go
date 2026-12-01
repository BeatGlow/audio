package bitstream

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/codec/matroska/ebml"
)

func BenchmarkMatroskaPacketReader(b *testing.B) {
	for _, test := range []struct {
		name       string
		mode       byte
		lace       []byte
		frames     int
		blocks     int
		videoSize  int
		packetSize int
		file       bool
	}{
		{name: "Simple", frames: 1, blocks: 1024},
		{name: "FixedLace", mode: 4, lace: []byte{3}, frames: 4, blocks: 512},
		{name: "XiphLace", mode: 2, lace: []byte{3, 240, 240, 240}, frames: 4, blocks: 512},
		{name: "EBMLLace", mode: 6, lace: []byte{3, 0x40, 0xf0, 0xbf, 0xbf}, frames: 4, blocks: 512},
		{name: "SparseFile", frames: 1, blocks: 128, videoSize: 64 << 10, file: true},
		{name: "SparseSmallFile", frames: 1, blocks: 128, videoSize: 64 << 10, packetSize: 100, file: true},
		{name: "SparseLargeFile", frames: 1, blocks: 128, videoSize: 64 << 10, packetSize: 480, file: true},
		{name: "DenseFile", frames: 1, blocks: 1024, file: true},
	} {
		b.Run(test.name, func(b *testing.B) {
			payloadSize := test.packetSize
			if payloadSize == 0 {
				payloadSize = 240
			}
			audio := matroskaPacketTestTrack(1, 2, ebml.CodecPCMLittle, nil)
			body := append([]byte{0x81, 0, 0, 0x80 | test.mode}, test.lace...)
			body = append(body, bytes.Repeat([]byte{0x21}, payloadSize*test.frames)...)
			packet := matroskaPacketTestElement(ebml.IDSimpleBlock, body)
			var blocks [][]byte
			if test.videoSize != 0 {
				audio = append(audio, matroskaPacketTestTrack(2, 1, "V_VP8", nil)...)
				body := append([]byte{0x82, 0, 0, 0x80}, make([]byte, test.videoSize)...)
				video := matroskaPacketTestElement(ebml.IDSimpleBlock, body)
				for range test.blocks {
					blocks = append(blocks, video, packet)
				}
			} else {
				for range test.blocks {
					blocks = append(blocks, packet)
				}
			}
			data := matroskaPacketTestFile(audio, blocks...)
			var source io.ReaderAt = bytes.NewReader(data)
			if test.file {
				path := filepath.Join(b.TempDir(), "interleaved.mka")
				if err := os.WriteFile(path, data, 0600); err != nil {
					b.Fatal(err)
				}
				file, err := os.Open(path)
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = file.Close() })
				source = file
			}
			ctx := b.Context()
			b.ReportAllocs()
			b.SetBytes(int64(payloadSize * test.blocks * test.frames))
			for b.Loop() {
				section := io.NewSectionReader(source, 0, int64(len(data)))
				section = ebml.FileReadWindow(ctx, section, source)
				input, tracks, err := ebml.OpenPacketTracks(ctx, section, ebml.CodecPCMLittle)
				if err != nil {
					b.Fatal(err)
				}
				cursor, err := ebml.NewPacketCursor(input, tracks[0])
				if err != nil {
					b.Fatal(err)
				}
				var packets, total int
				for {
					packet, err := cursor.NextPacket()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
					packets++
					total += len(packet.Data)
				}
				if want := test.frames * test.blocks; packets != want || total != want*payloadSize {
					b.Fatalf("read %d packets and %d bytes, want %d and %d", packets, total, want, want*payloadSize)
				}
			}
		})
	}
}
