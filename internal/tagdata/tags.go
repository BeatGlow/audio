// Package tagdata defines the values shared by the codec metadata parsers.
package tagdata

import (
	"context"
	"io"
)

// Key identifies a canonical metadata field.
type Key string

const (
	Title       Key = "title"
	Artist      Key = "artist"
	Album       Key = "album"
	AlbumArtist Key = "album_artist"
	NowPlaying  Key = "now_playing"
	Station     Key = "station"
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
	Scope     Scope
}

// Text combines a source field with its optional canonical mapping.
type Text struct {
	SourceTag
	Key Key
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
}

// NewArtwork records an already validated byte extent.
func NewArtwork(source io.ReaderAt, offset, size int64, mime string, role ArtworkRole, description string) Artwork {
	return Artwork{
		MIMEType: mime, Role: role, Description: description, Size: size,
		source: independentSource(source), offset: offset, length: size,
	}
}

// Open returns an independent reader for the original encoded artwork.
func (a Artwork) Open(ctx context.Context) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.source == nil {
		return nil, io.EOF
	}
	return io.NopCloser(io.NewSectionReader(WithReadContext(ctx, a.source), a.offset, a.length)), nil
}

// WithReadContext checks cancellation between metadata reads. Artwork views
// acquire their own context when opened.
func WithReadContext(ctx context.Context, source io.ReaderAt) io.ReaderAt {
	return contextReaderAt{ctx, source}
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
