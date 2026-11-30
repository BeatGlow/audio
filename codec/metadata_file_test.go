package codec_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func ExampleReadMetadata() {
	// A minimal ID3 tag stands in for an open audio file.
	input := bytes.NewReader([]byte(
		"ID3\x03\x00\x00\x00\x00\x00\x14" +
			"TIT2\x00\x00\x00\x0a\x00\x00\x00Night Sky",
	))
	metadata, err := codec.ReadMetadata(context.Background(), input, input.Size())
	if err != nil {
		panic(err)
	}
	fmt.Println(metadata.Title())

	// Output: Night Sky
}

func TestReadMetadataKeepsNativeFieldsAndLazyArtworkOnOpenMP3(t *testing.T) {
	mp3Data, err := os.ReadFile("../testdata/mp3-left-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}
	image := []byte{0xff, 0xd8, 0xff, 0xd9}
	frame := func(name string, body []byte) []byte {
		header := append([]byte(name), 0, 0, 0, byte(len(body)), 0, 0)
		return append(header, body...)
	}
	data := frame("TIT2", []byte("\x03Recording"))
	data = append(data, frame("TPE1", []byte("\x03Lead\x00Guest"))...)
	data = append(data, frame("TXXX", []byte("\x03Custom field\x00"))...)
	for _, field := range [][2]string{{"TCON", "(17)Folk"}, {"TDRC", "2024-02"}, {"TRCK", "03/12"}, {"TPOS", "2/3"}} {
		data = append(data, frame(field[0], append([]byte{3}, field[1]...))...)
	}
	data = append(data, frame("APIC", append([]byte("\x03image/jpeg\x00\x03Original\x00"), image...))...)
	tagged := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, byte(len(data) >> 7), byte(len(data) & 0x7f)}
	tagged = append(append(tagged, data...), mp3Data...)
	file := bytes.NewReader(tagged)
	if _, err := file.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	metadata, err := codec.ReadMetadata(ctx, file, file.Size())
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if offset, _ := file.Seek(0, io.SeekCurrent); offset != 5 {
		t.Fatalf("metadata scan moved the file cursor to %d", offset)
	}
	if got := metadata.Title(); got != "Recording" {
		t.Errorf("title = %q", got)
	}
	if got := metadata.Artists(); !slices.Equal(got, []string{"Lead", "Guest"}) {
		t.Errorf("artists = %v", got)
	}
	if raw := metadata.SourceTags(); len(raw) != 7 || raw[2].Qualifier != "Custom field" ||
		!slices.Equal(raw[2].Values, []string{""}) {
		t.Errorf("source tags = %+v", raw)
	}
	if !slices.Equal(metadata.Genres(), []string{"Rock", "Folk"}) || metadata.Date() != "2024-02" ||
		metadata.TrackNumber() != "3" || metadata.DiscNumber() != "2" || metadata.SourceTags()[5].Values[0] != "03/12" {
		t.Fatalf("release metadata = %+v", metadata.SourceTags())
	}
	if metadata.TrackCount() != 12 || metadata.DiscCount() != 3 {
		t.Fatalf("track count = %d, disc count = %d, want 12 and 3", metadata.TrackCount(), metadata.DiscCount())
	}
	artwork := metadata.Artwork()
	if len(artwork) != 1 || artwork[0].Role != tag.ArtworkFront {
		t.Fatalf("artwork = %+v", artwork)
	}
	artwork[0].Size++
	reader, err := artwork[0].Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	got, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(got, image) {
		t.Fatalf("cover image = %x, %v", got, err)
	}
	stream, err := audio.NewDecoder[float32](t.Context(), bytes.NewBuffer(tagged))
	if err != nil {
		t.Fatal(err)
	}
	if stream.Metadata().Title() != metadata.Title() {
		t.Fatalf("stream metadata title = %q", stream.Metadata().Title())
	}
	fileDecoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(tagged))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fileDecoder.Close() }()
	gotPCM, err := stream.NextBlock()
	if err != nil {
		t.Fatal(err)
	}
	wantPCM, err := fileDecoder.NextBlock()
	if err != nil || !slices.Equal(gotPCM[0], wantPCM[0]) {
		t.Fatalf("stream tag reading changed the PCM: %v", err)
	}
	cover := stream.Metadata().Artwork()
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	checkStreamArtwork(t, cover, image)
}

func TestForwardOnlyFLACKeepsLargeArtworkAfterClose(t *testing.T) {
	// The encoded picture exceeds the old 4 MiB streaming picture limit.
	image := bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xd9}, (4<<20)/4+1)
	const mime = "image/jpeg"
	picture := binary.BigEndian.AppendUint32(nil, 3)
	picture = binary.BigEndian.AppendUint32(picture, uint32(len(mime)))
	picture = append(picture, mime...)
	picture = append(picture, make([]byte, 4+16)...)
	picture = binary.BigEndian.AppendUint32(picture, uint32(len(image)))
	length := len(picture) + len(image)

	info := make([]byte, 34)
	binary.BigEndian.PutUint16(info[:2], 16)
	binary.BigEndian.PutUint16(info[2:4], 16)
	binary.BigEndian.PutUint64(info[10:18], 44100<<44|15<<36)
	data := append([]byte("fLaC\x00\x00\x00\x22"), info...)
	data = binary.BigEndian.AppendUint32(data, 0x86000000|uint32(length))
	data = append(data, picture...)

	// MultiReader implements neither Seek nor ReadAt.
	input := io.MultiReader(bytes.NewReader(data), bytes.NewReader(image))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	decoder, err := audio.NewDecoder[int32](ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	cover := decoder.Metadata().Artwork()
	if err := decoder.Close(); err != nil {
		t.Fatal(err)
	}
	cancel()
	checkStreamArtwork(t, cover, image)
}

func checkStreamArtwork(t *testing.T, cover []tag.Artwork, want []byte) {
	t.Helper()
	if len(cover) != 1 || cover[0].Size != int64(len(want)) {
		t.Fatalf("stream artwork = %+v, want one cover of %d bytes", cover, len(want))
	}
	first, err := cover[0].Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	var prefix [2]byte
	if _, err := io.ReadFull(first, prefix[:]); err != nil {
		t.Fatal(err)
	}
	second, err := cover[0].Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	if got, err := io.ReadAll(second); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("second reader returned %d artwork bytes, %v", len(got), err)
	}
	if got, err := io.ReadAll(first); err != nil || !bytes.Equal(prefix[:], want[:len(prefix)]) || !bytes.Equal(got, want[len(prefix):]) {
		t.Fatalf("first reader returned %d remaining artwork bytes, %v", len(got), err)
	}
}

func TestReadMetadataPreservesRepeatedFLACArtistsAndOriginalNames(t *testing.T) {
	writeString := func(buffer []byte, value string) []byte {
		return append(binary.LittleEndian.AppendUint32(buffer, uint32(len(value))), value...)
	}
	values := []string{"TITLE=Live", "artist=One", "ARTIST=Two", "AlbumArtist=Ensemble", "CUSTOM=Native value", "genre=Jazz", "GENRE=Fusion", "DATE=2023", "TRACKNUMBER=0", "tracknumber=07/14", "DISCNUMBER=2"}
	comments := binary.LittleEndian.AppendUint32(writeString(nil, "fixture"), uint32(len(values)))
	for _, value := range values {
		comments = writeString(comments, value)
	}
	data := append([]byte("fLaC\x00\x00\x00\x22"), make([]byte, 34)...)
	data = append(data, 0x84, 0, byte(len(comments)>>8), byte(len(comments)))
	data = append(data, comments...)
	metadata, err := codec.ReadMetadata(t.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.First(tag.Title) != "Live" || metadata.Album() != "" ||
		!slices.Equal(metadata.Artists(), []string{"One", "Two"}) ||
		!slices.Equal(metadata.Values(tag.Artists), []string{"One", "Two"}) ||
		!slices.Equal(metadata.AlbumArtists(), []string{"Ensemble"}) {
		t.Fatalf("metadata does not preserve the title and artist credits: %+v", metadata.SourceTags())
	}
	if !slices.Equal(metadata.Values(tag.Genres), []string{"Jazz", "Fusion"}) || metadata.First(tag.Date) != "2023" ||
		metadata.First(tag.TrackNumber) != "7" || metadata.First(tag.DiscNumber) != "2" {
		t.Fatalf("release metadata = %+v", metadata.SourceTags())
	}
	if tags := metadata.SourceTags(); len(tags) != len(values) || tags[1].Name != "artist" ||
		!slices.Equal(tags[4].Values, []string{"Native value"}) {
		t.Fatalf("source tags = %+v", tags)
	}
	if metadata.First(tag.Unknown) != "" || len(metadata.Values(tag.Unknown)) != 0 {
		t.Fatal("unknown keys must not return canonical metadata")
	}
}

func TestReadMetadataRejectsNilContextBeforeOpeningInput(t *testing.T) {
	var ctx context.Context
	if _, err := codec.ReadMetadata(ctx, nil, 0); !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context returned %v", err)
	}
}
