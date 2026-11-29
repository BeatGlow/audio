package codec

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func FuzzReadMetadata(f *testing.F) {
	f.Add([]byte("RIFF\x1a\x00\x00\x00WAVELIST\x0e\x00\x00\x00INFOINAM\x02\x00\x00\x00A\x00"))
	f.Add([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte("fLaC\x84\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00"))
	apic := []byte("\x00image/jpeg\x00\x03\x00\xff\xd8\xff\x00\xe1\xff\xd9")
	frame := append([]byte{'A', 'P', 'I', 'C', 0, 0, 0, byte(len(apic)), 0, 2}, apic...)
	f.Add(append([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(frame))}, frame...))
	mka := matroskaPacketTestFile(matroskaPacketTestTrack(1, 2, matroskaAC3, nil))
	tags := matroskaPacketTestElement(
		matroskaTags,
		matroskaMetadataTestTag(30, 0, matroskaMetadataTestText("TITLE", "Track")),
	)
	f.Add(matroskaMetadataTestFile(f, mka, tags, false))

	f.Fuzz(func(t *testing.T, data []byte) {
		reader := bytes.NewReader(data)
		metadata, _ := ReadMetadata(t.Context(), reader, int64(len(data)))
		if offset, err := reader.Seek(0, io.SeekCurrent); offset != 0 || err != nil {
			t.Fatalf("metadata read left input at %d, %v", offset, err)
		}
		for _, artwork := range metadata.Artwork() {
			image, err := artwork.Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			n, err := io.Copy(io.Discard, image)
			if closeErr := image.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatal(err)
			}
			if n > int64(len(data)) || (err == nil && artwork.Size >= 0 && n != artwork.Size) {
				t.Fatalf(
					"image supplied %d bytes, expected %d in %d bytes of input, error %v",
					n,
					artwork.Size,
					len(data),
					err,
				)
			}
		}
	})
}
