package audio

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/tag"
)

// TagScope identifies the part of the source a tag describes.
type TagScope uint8

const (
	TagScopeFile TagScope = iota
	TagScopeTrack
	TagScopeAlbum
	TagScopeStream
)

// SourceTag retains a text value in its native namespace.
type SourceTag struct {
	Namespace string
	Name      string
	Qualifier string
	Values    []string
	Language  string
	// Locale is the native locale indicator when the format stores one.
	Locale uint32
	Scope  TagScope
	// Key identifies the canonical field when the decoder recognizes one.
	Key tag.Key
	// Normalized contains decoded values when they differ from Values.
	Normalized []string
}

// ArtworkRole identifies how the source classified an image.
type ArtworkRole uint8

const (
	ArtworkOther ArtworkRole = iota
	ArtworkFront
	ArtworkBack
)

// Artwork gives access to an original encoded image.
type Artwork struct {
	MIMEType    string
	Role        ArtworkRole
	Description string
	// Size is the length of the encoded image, or -1 when unknown until read.
	Size int64
	open func(context.Context) (io.ReadCloser, error)
}

// Open returns an independent reader for the original encoded image.
// A nil context returns [ErrNilContext].
func (a Artwork) Open(ctx context.Context) (io.ReadCloser, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.open == nil {
		return nil, io.EOF
	}
	return a.open(ctx)
}

// Metadata is a snapshot of the tags and artwork associated with audio.
// Its zero value represents an audio source with no reported metadata.
type Metadata struct {
	texts   []SourceTag
	artwork []Artwork
}

// First returns the first nonempty value for key, or an empty string.
func (m Metadata) First(key tag.Key) string {
	if key == tag.Unknown {
		return ""
	}
	var first string
	best := -1
	for _, tag := range m.texts {
		priority := tagPriority(key, tag.Scope)
		if tag.Key != key || priority <= best {
			continue
		}
		for _, value := range lookupValues(tag) {
			value = normalizedTagValue(key, value)
			if value != "" {
				first, best = value, priority
				break
			}
		}
	}
	return first
}

// Values returns nonempty values at the most specific scope, in source order.
// The returned slice belongs to the caller.
func (m Metadata) Values(key tag.Key) []string {
	if key == tag.Unknown {
		return nil
	}
	var values []string
	best := -1
	for _, tag := range m.texts {
		if tag.Key != key {
			continue
		}
		priority := tagPriority(key, tag.Scope)
		if priority < best {
			continue
		}
		for _, value := range lookupValues(tag) {
			value = normalizedTagValue(key, value)
			if value == "" {
				continue
			}
			if priority > best {
				values, best = values[:0], priority
			}
			values = append(values, value)
		}
	}
	return values
}

func normalizedTagValue(key tag.Key, value string) string {
	if key != tag.TrackNumber && key != tag.DiscNumber {
		return value
	}
	number, _, _ := strings.Cut(value, "/")
	index, err := strconv.ParseUint(strings.TrimSpace(number), 10, 32)
	if err != nil || index == 0 {
		return ""
	}
	return strconv.FormatUint(index, 10)
}

func tagPriority(key tag.Key, scope TagScope) int {
	if scope == TagScopeAlbum && (key == tag.Album || key == tag.AlbumArtists) {
		return 4
	}
	switch scope {
	case TagScopeStream:
		return 3
	case TagScopeTrack:
		return 2
	case TagScopeFile:
		return 1
	default:
		return 0
	}
}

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
func (m Metadata) SourceTags() []SourceTag { return cloneTags(m.texts) }

// Artwork returns descriptions of embedded images in source order.
func (m Metadata) Artwork() []Artwork { return slices.Clone(m.artwork) }

func lookupValues(field SourceTag) []string {
	if field.Normalized != nil {
		return field.Normalized
	}
	return field.Values
}

func cloneTags(fields []SourceTag) []SourceTag {
	out := slices.Clone(fields)
	for i := range out {
		out[i].Values = slices.Clone(out[i].Values)
		out[i].Normalized = slices.Clone(out[i].Normalized)
	}
	return out
}

// NewMetadata builds a snapshot from the decoder's fields and artwork.
func NewMetadata(fields []SourceTag, artwork []Artwork) Metadata {
	return Metadata{
		texts:   cloneTags(fields),
		artwork: slices.Clone(artwork),
	}
}

// NewArtwork describes artwork that open returns as an independent encoded stream.
func NewArtwork(mime string, role ArtworkRole, description string, size int64, open func(context.Context) (io.ReadCloser, error)) Artwork {
	return Artwork{
		MIMEType:    mime,
		Role:        role,
		Description: description,
		Size:        size,
		open:        open,
	}
}

// MetadataUpdate describes a snapshot at a presentation frame.
type MetadataUpdate struct {
	Frame    int64
	Exact    bool
	Metadata Metadata
}
