package bitstream

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/codec/matroska/ebml"
)

func BenchmarkMatroskaMetadata(b *testing.B) {
	webm, err := os.ReadFile("../../../testdata/vorbis-stereo.webm")
	if err != nil {
		b.Fatal(err)
	}
	b.Run("TaggedWebM", func(b *testing.B) {
		benchmarkMatroskaMetadataBytes(b, webm, "Vorbis tones")
	})

	// Keep tags after an unknown-size cluster, where the reader must
	// walk block headers to find the cluster boundary.
	const title = "Live recording"
	live := benchmarkMatroskaLiveMetadata(120, title)
	b.Run("TagsAfterUnknownCluster", func(b *testing.B) {
		benchmarkMatroskaMetadataBytes(b, live, title)
	})
	b.Run("FileTagsAfterUnknownCluster", func(b *testing.B) {
		benchmarkMatroskaMetadataFile(b, live, title)
	})
	b.Run("FileTagsAfterUnknownClusterWideSizes", func(b *testing.B) {
		benchmarkMatroskaMetadataFile(b, benchmarkMatroskaLiveMetadata(320, title), title)
	})
}

func benchmarkMatroskaLiveMetadata(packetSize int, title string) []byte {
	const packets = 6000
	block := matroskaPacketTestElement(ebml.IDSimpleBlock, append([]byte{0x81, 0, 0, 0x80}, make([]byte, packetSize)...))
	tracks := matroskaPacketTestElement(ebml.IDTracks, matroskaPacketTestTrack(1, 2, ebml.CodecOpus, nil))
	tags := matroskaPacketTestElement(ebml.IDTags, matroskaMetadataTestTag(
		30, 0, matroskaMetadataTestText("TITLE", title),
	))
	data := append(tracks, 0x1f, 0x43, 0xb6, 0x75, 0xff, 0xe7, 0x81, 0)
	data = append(data, bytes.Repeat(block, packets)...)
	data = append(data, tags...)
	return matroskaProbeTestFile("webm", data)
}

func benchmarkMatroskaMetadataFile(b *testing.B, data []byte, title string) {
	b.Helper()
	path := filepath.Join(b.TempDir(), "live.webm")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		b.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = file.Close() })
	b.ReportAllocs()
	for b.Loop() {
		tags, err := ebml.ReadTags(b.Context(), file, int64(len(data)), 0)
		if err != nil || tags.Metadata().Title() != title {
			b.Fatalf("metadata title = %q, error = %v", tags.Metadata().Title(), err)
		}
	}
}

func benchmarkMatroskaMetadataBytes(b *testing.B, data []byte, title string) {
	b.Helper()
	input := bytes.NewReader(data)
	b.ReportAllocs()
	for b.Loop() {
		tags, err := ebml.ReadTags(b.Context(), input, input.Size(), 0)
		if err != nil || tags.Metadata().Title() != title {
			b.Fatalf("metadata title = %q, error = %v", tags.Metadata().Title(), err)
		}
	}
}
