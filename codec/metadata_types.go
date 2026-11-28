package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/internal/audiocodec"
	"github.com/BeatGlow/audio/tag"
)

// Metadata is a snapshot of a source's tags and artwork.
type Metadata struct {
	native audiocodec.Metadata
}

// MetadataUpdate describes the snapshot at a presentation frame.
type MetadataUpdate struct {
	Frame    int64
	Exact    bool
	Metadata Metadata
}

// TagScope identifies the part of the source a tag describes.
type TagScope uint8

const (
	TagScopeFile   TagScope = TagScope(audiocodec.TagScopeFile)
	TagScopeTrack  TagScope = TagScope(audiocodec.TagScopeTrack)
	TagScopeAlbum  TagScope = TagScope(audiocodec.TagScopeAlbum)
	TagScopeStream TagScope = TagScope(audiocodec.TagScopeStream)
)

// SourceTag retains text in its native namespace.
type SourceTag struct {
	Namespace string
	Name      string
	Qualifier string
	Values    []string
	Language  string
	// Locale is the native locale indicator when the format stores one.
	Locale uint32
	Scope  TagScope
}

// ArtworkRole identifies how the source classified an image.
type ArtworkRole uint8

const (
	ArtworkOther ArtworkRole = ArtworkRole(audiocodec.ArtworkOther)
	ArtworkFront ArtworkRole = ArtworkRole(audiocodec.ArtworkFront)
	ArtworkBack  ArtworkRole = ArtworkRole(audiocodec.ArtworkBack)
)

// Artwork gives access to an original encoded image.
type Artwork struct {
	MIMEType    string
	Role        ArtworkRole
	Description string
	// Size is the encoded byte length, or -1 if unknown until read.
	Size   int64
	native audiocodec.Artwork
}

// Open returns an independent reader for the original encoded image.
func (a Artwork) Open(ctx context.Context) (io.ReadCloser, error) { return a.native.Open(ctx) }

// First returns the first nonempty value for key, or an empty string.
func (m Metadata) First(key tag.Key) string { return m.native.First(key) }

// Values returns normalized values for key in source order.
func (m Metadata) Values(key tag.Key) []string { return m.native.Values(key) }

// Title returns the title, or an empty string.
func (m Metadata) Title() string { return m.First(tag.Title) }

// Artists returns the performers in source order.
func (m Metadata) Artists() []string { return m.Values(tag.Artists) }

// Album returns the album, or an empty string.
func (m Metadata) Album() string { return m.First(tag.Album) }

// AlbumArtists returns the credited album artists in source order.
func (m Metadata) AlbumArtists() []string { return m.Values(tag.AlbumArtists) }

// Genres returns the musical styles in source order.
func (m Metadata) Genres() []string { return m.Values(tag.Genres) }

// Date returns the tagged release or recording date, or an empty string.
func (m Metadata) Date() string { return m.First(tag.Date) }

// TrackNumber returns the positive decimal track number, or an empty string.
func (m Metadata) TrackNumber() string { return m.First(tag.TrackNumber) }

// DiscNumber returns the positive decimal disc number, or an empty string.
func (m Metadata) DiscNumber() string { return m.First(tag.DiscNumber) }

// SourceTags returns copies of all parsed text tags, including empty values.
func (m Metadata) SourceTags() []SourceTag {
	native := m.native.SourceTags()
	if len(native) == 0 {
		return nil
	}
	tags := make([]SourceTag, len(native))
	for i, field := range native {
		tags[i] = SourceTag{
			Namespace: field.Namespace, Name: field.Name, Qualifier: field.Qualifier,
			Values: field.Values, Language: field.Language, Locale: field.Locale, Scope: TagScope(field.Scope),
		}
	}
	return tags
}

// Artwork returns descriptions of the embedded images in source order.
func (m Metadata) Artwork() []Artwork {
	native := m.native.Artwork()
	if len(native) == 0 {
		return nil
	}
	artwork := make([]Artwork, len(native))
	for i, image := range native {
		artwork[i] = Artwork{
			MIMEType: image.MIMEType, Role: ArtworkRole(image.Role), Description: image.Description,
			Size: image.Size, native: image,
		}
	}
	return artwork
}
