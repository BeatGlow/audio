// Package tagdata defines the values shared by the codec metadata parsers.
package tagdata

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/tag"
)

// Scope identifies the part of a source described by a tag.
type Scope uint8

const (
	File Scope = iota
	SelectedTrack
	AlbumScope
	Stream
)

// SourceTag retains a text field as represented by its source format.
type SourceTag struct {
	Namespace string
	Name      string
	Qualifier string
	Values    []string
	Language  string
	Locale    uint32
	Scope     Scope
}

// Text combines a source field with its optional canonical mapping.
type Text struct {
	SourceTag
	Key tag.Key

	// Normalized is set by format readers that decode a native value.
	Normalized []string
}

func (t Text) LookupValues() []string {
	if t.Normalized != nil {
		return t.Normalized
	}
	return t.Values
}

// ArtworkRole describes how the source identified an image.
type ArtworkRole uint8

const (
	Other ArtworkRole = iota
	FrontCover
	BackCover
)

// Artwork is a bounded view of an encoded image. Its input must remain open
// while the returned reader is in use.
type Artwork struct {
	MIMEType    string
	Role        ArtworkRole
	Description string
	Size        int64

	source io.ReaderAt
	offset int64
	length int64
	decode func(io.Reader) io.Reader
}

// NewArtwork records an already validated byte extent.
func NewArtwork(source io.ReaderAt, offset, size int64, mime string, role ArtworkRole, description string) Artwork {
	return Artwork{
		MIMEType:    mime,
		Role:        role,
		Description: description,
		Size:        size,
		source:      independentSource(source),
		offset:      offset,
		length:      size,
	}
}

// NewTransformedArtwork records a stored byte extent that is decoded on open.
// A decoded size of -1 means it cannot be determined from the headers.
func NewTransformedArtwork(source io.ReaderAt, offset, storedSize, decodedSize int64, mime string, role ArtworkRole, description string, decode func(io.Reader) io.Reader) Artwork {
	artwork := NewArtwork(source, offset, storedSize, mime, role, description)
	artwork.Size, artwork.decode = decodedSize, decode
	return artwork
}

// Open returns an independent reader for the original encoded artwork.
func (a Artwork) Open(ctx context.Context) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.source == nil {
		return nil, io.EOF
	}
	var reader io.Reader = io.NewSectionReader(WithReadContext(ctx, a.source), a.offset, a.length)
	if a.decode != nil {
		reader = a.decode(reader)
	}
	return io.NopCloser(reader), nil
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
	Texts    []Text
	Pictures []Artwork
}
