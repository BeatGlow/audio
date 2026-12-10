// Package tagdata reads ID3v2, Vorbis comment and ICY tags.
package tagdata

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/tag"
)

// NewArtwork records an already validated byte extent.
func NewArtwork(source io.ReaderAt, offset, size int64, mime string, role tag.ArtworkRole, description string) tag.Artwork {
	return newArtwork(source, offset, size, size, mime, role, description, nil)
}

// NewTransformedArtwork records a stored byte extent that is decoded on open.
// A decoded size of -1 means it cannot be determined from the headers.
func NewTransformedArtwork(source io.ReaderAt, offset, storedSize, decodedSize int64, mime string, role tag.ArtworkRole, description string, decode func(io.Reader) io.Reader) tag.Artwork {
	return newArtwork(source, offset, storedSize, decodedSize, mime, role, description, decode)
}

// newArtwork builds artwork whose Open returns an independent reader for the
// stored extent, decoded when decode is set.
func newArtwork(source io.ReaderAt, offset, storedSize, size int64, mime string, role tag.ArtworkRole, description string, decode func(io.Reader) io.Reader) tag.Artwork {
	source = independentSource(source)
	return tag.NewArtwork(mime, role, description, size, func(ctx context.Context) (io.ReadCloser, error) {
		var reader io.Reader = io.NewSectionReader(WithReadContext(ctx, source), offset, storedSize)
		if decode != nil {
			reader = decode(reader)
		}
		return io.NopCloser(reader), nil
	})
}

// WithReadContext checks cancellation between metadata reads. Artwork views
// acquire their own context when opened.
func WithReadContext(ctx context.Context, source io.ReaderAt) io.ReaderAt {
	return contextReaderAt{
		ctx,
		source,
	}
}

func independentSource(source io.ReaderAt) io.ReaderAt {
	switch r := source.(type) {
	case contextReaderAt:
		return independentSource(r.source)
	case *io.SectionReader:
		base, offset, size := r.Outer()
		return io.NewSectionReader(independentSource(base), offset, size)
	default:
		return source
	}
}

type contextReaderAt struct {
	ctx    context.Context
	source io.ReaderAt
}

func (r contextReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.ReadAt(p, offset)
}

// Result holds the parsed fields and pictures from an audio source.
type Result struct {
	Texts    []tag.SourceTag
	Pictures []tag.Artwork
}
