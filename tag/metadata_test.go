package tag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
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
	if reader, err := artwork.Open(ctx); reader != nil || !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context artwork open returned %v, %v", reader, err)
	}
}
