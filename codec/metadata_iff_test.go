package codec_test

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func TestWAVEMetadataReadsLeadingAndTrailingInfoWithoutChangingPCM(t *testing.T) {
	order := binary.LittleEndian
	wav, want := metadataWave(32)
	leading := append([]byte("INFO"), metadataChunk(order, "INAM", []byte("Recording\x00"))...)
	trailing := append([]byte("INFO"), metadataChunk(order, "IART", []byte("Performer\x00"))...)
	trailing = append(trailing, metadataChunk(order, "IPRD", []byte("Release\x00"))...)
	trailing = append(trailing, metadataChunk(order, "IGNR", []byte("Rock\x00"))...)
	trailing = append(trailing, metadataChunk(order, "ICRD", []byte("2026\x00"))...)
	trailing = append(trailing, metadataChunk(order, "ITRK", []byte("4\x00"))...)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{
			"RIFF",
			slices.Concat(
				wav[:36],
				metadataChunk(order, "LIST", leading),
				wav[36:],
				metadataChunk(order, "LIST", trailing),
			),
		},
		{
			"RF64",
			makeTaggedRF64(wav, leading, trailing),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "RIFF" {
				order.PutUint32(tc.data[4:], uint32(len(tc.data)-8))
			}
			file := bytes.NewReader(tc.data)
			metadata, err := codec.ReadMetadata(t.Context(), file, file.Size())
			if err != nil {
				t.Fatal(err)
			}
			if metadata.Title() != "Recording" || metadata.Album() != "Release" ||
				!slices.Equal(metadata.Artists(), []string{"Performer"}) {
				t.Fatalf("file metadata = %+v", metadata.SourceTags())
			}
			if !slices.Equal(metadata.Genres(), []string{"Rock"}) || metadata.Date() != "2026" ||
				metadata.TrackNumber() != "4" || metadata.DiscNumber() != "" {
				t.Fatalf("release metadata = %+v", metadata.SourceTags())
			}
			stream, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			if stream.Metadata().Title() != "Recording" {
				t.Fatalf("leading metadata = %+v", stream.Metadata().SourceTags())
			}
			block, err := stream.NextBlock()
			if err != nil || !slices.Equal(block[0], want) {
				t.Fatalf("stream PCM = %+v, %v", block, err)
			}
		})
	}
}

func TestForwardOnlyWAVEKeepsLeadingArtworkAfterClose(t *testing.T) {
	wav, wantPCM := metadataWave(32)
	image := []byte{0xff, 0xd8, 0xff, 0xd9}
	apic := append([]byte("\x00image/jpeg\x00\x03\x00"), image...)
	frame := append([]byte{'A', 'P', 'I', 'C', 0, 0, 0, byte(len(apic)), 0, 0}, apic...)
	id3 := append([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(frame))}, frame...)
	order := binary.LittleEndian
	data := slices.Concat(wav[:36], metadataChunk(order, "id3 ", id3), wav[36:])
	order.PutUint32(data[4:], uint32(len(data)-8))

	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data))
	if err != nil {
		t.Fatal(err)
	}
	cover := decoder.Metadata().Artwork()
	pcm, err := decoder.NextBlock()
	if err != nil || !slices.Equal(pcm[0], wantPCM) {
		t.Fatalf("stream PCM = %+v, %v", pcm, err)
	}
	if err := decoder.Close(); err != nil {
		t.Fatal(err)
	}
	checkStreamArtwork(t, cover, image)
}

func TestAIFFMetadataKeepsNativeAuthorAndPostAudioComments(t *testing.T) {
	order := binary.BigEndian
	common := []byte{0, 1, 0, 0, 0, 1, 0, 16, 0x40, 0x0e, 0xac, 0x44, 0, 0, 0, 0, 0, 0}
	sound := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0x12, 0x34}
	comment := []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 3, 'o', 'd', 'd', 0}
	data := slices.Concat(
		[]byte("FORM\x00\x00\x00\x00AIFF"),
		metadataChunk(order, "COMM", common),
		metadataChunk(order, "NAME", []byte("Study")),
		metadataChunk(order, "SSND", sound),
		metadataChunk(order, "AUTH", []byte("Composer")),
		metadataChunk(order, "COMT", comment),
	)
	order.PutUint32(data[4:], uint32(len(data)-8))
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	metadata := decoder.Metadata()
	fields := metadata.SourceTags()
	if metadata.Title() != "Study" || len(metadata.Values(tag.Artists)) != 0 ||
		len(fields) != 3 || !slices.Equal(fields[1].Values, []string{"Composer"}) ||
		!slices.Equal(fields[2].Values, []string{"odd"}) {
		t.Fatalf("AIFF metadata = %+v", fields)
	}
	block, err := decoder.NextBlock()
	if err != nil || !slices.Equal(block[0], []int32{0x1234}) {
		t.Fatalf("AIFF PCM = %+v, %v", block, err)
	}
}

func metadataChunk(order binary.ByteOrder, id string, body []byte) []byte {
	var size [4]byte
	order.PutUint32(size[:], uint32(len(body)))
	chunk := append([]byte(id), size[:]...)
	chunk = append(chunk, body...)
	if len(body)%2 != 0 {
		chunk = append(chunk, 0)
	}
	return chunk
}

func makeTaggedRF64(wav, leading, trailing []byte) []byte {
	order := binary.LittleEndian
	dataHeader := []byte("data\xff\xff\xff\xff")
	result := slices.Concat(
		[]byte("RF64\xff\xff\xff\xffWAVE"),
		metadataChunk(order, "ds64", make([]byte, 28)),
		wav[12:36],
		metadataChunk(order, "LIST", leading),
		dataHeader, wav[44:],
		metadataChunk(order, "LIST", trailing),
	)
	order.PutUint64(result[20:], uint64(len(result)-8))
	order.PutUint64(result[28:], uint64(len(wav)-44))
	return result
}
