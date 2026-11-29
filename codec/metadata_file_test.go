package codec_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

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
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, byte(len(data) >> 7), byte(len(data) & 0x7f)}
	tag = append(append(tag, data...), mp3Data...)
	file := bytes.NewReader(tag)
	if _, err := file.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	metadata, err := codec.ReadMetadata(ctx, file, int64(len(tag)))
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
	artwork := metadata.Artwork()
	if len(artwork) != 1 || artwork[0].Role != audio.ArtworkFront {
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
	stream, err := audio.NewDecoderContext[float32](t.Context(), bytes.NewBuffer(tag), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if stream.Metadata().Title() != metadata.Title() {
		t.Fatalf("stream metadata title = %q", stream.Metadata().Title())
	}
	fileDecoder, err := audio.NewDecoderContext[float32](t.Context(), bytes.NewReader(tag), nil)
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
