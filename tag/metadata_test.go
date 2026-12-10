package tag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
)

func ExampleMetadata() {
	// A decoder supplies source fields with their canonical keys.
	fields := []SourceTag{
		{
			Namespace: "vorbis",
			Name:      "TITLE",
			Key:       Title,
			Values:    []string{"Night Flight"},
		},
	}
	metadata := NewMetadata(fields, nil)
	fmt.Println(metadata.Title())
	fmt.Println(metadata.SourceTags()[0].Name)

	// Output:
	// Night Flight
	// TITLE
}

func ExampleArtwork_Open() {
	// A stream decoder keeps the encoded image after reading its tag.
	image := []byte{0xff, 0xd8, 0xff, 0xd9}
	cover := NewArtwork(
		"image/jpeg",
		ArtworkFront,
		"Front cover",
		int64(len(image)),
		func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(image)), nil
		},
	)
	reader, err := cover.Open(context.Background())
	if err != nil {
		panic(err)
	}
	defer func() { _ = reader.Close() }()
	encoded, err := io.ReadAll(reader)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%s %x\n", cover.MIMEType, encoded)

	// Output: image/jpeg ffd8ffd9
}

func TestArtworkRejectsNilContext(t *testing.T) {
	artwork := NewArtwork(
		"image/png",
		ArtworkFront,
		"cover",
		5,
		func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewBufferString("cover")), nil
		},
	)
	var ctx context.Context
	reader, err := artwork.Open(ctx)
	if reader != nil || !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context artwork open returned %v, %v", reader, err)
	}
	// One nil-context error serves every API, so callers match audio.ErrNilContext.
	if !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context artwork error %v does not match audio.ErrNilContext", err)
	}
}
