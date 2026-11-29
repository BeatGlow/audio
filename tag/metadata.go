package tag

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

// ErrNilContext reports that opening artwork requires a non-nil context.
var ErrNilContext = errors.New("tag: nil context")

// Scope identifies the part of the source a tag describes.
type Scope uint8

const (
	// ScopeFile describes the file or container as a whole.
	ScopeFile Scope = iota
	// ScopeTrack describes the selected audio track.
	ScopeTrack
	// ScopeAlbum describes the containing album.
	ScopeAlbum
	// ScopeStream describes a live stream.
	ScopeStream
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
	Scope  Scope
	// Key identifies the canonical field when the decoder recognizes one.
	Key Key
	// Normalized contains decoded values when they differ from Values.
	Normalized []string
}

// ArtworkRole identifies how the source classified an image.
type ArtworkRole uint8

const (
	// ArtworkOther identifies an image with an unspecified or different role.
	ArtworkOther ArtworkRole = iota
	// ArtworkFront identifies the front cover.
	ArtworkFront
	// ArtworkBack identifies the back cover.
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

// Open returns a reader positioned at the start of the original encoded
// image. Each call has its own cursor. Close the reader after use.
// A nil context returns [ErrNilContext].
//
// Artwork retained by a forward-only decoder stays readable after the
// decoder and its input close. For file-backed artwork, keep the input
// open until the returned reader is closed.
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
func (m Metadata) First(key Key) string {
	if key == Unknown {
		return ""
	}
	var first string
	best := -1
	for _, field := range m.texts {
		priority := tagPriority(key, field.Scope)
		if field.Key != key || priority <= best {
			continue
		}
		for _, value := range lookupValues(field) {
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
func (m Metadata) Values(key Key) []string {
	if key == Unknown {
		return nil
	}
	var values []string
	best := -1
	for _, field := range m.texts {
		if field.Key != key {
			continue
		}
		priority := tagPriority(key, field.Scope)
		if priority < best {
			continue
		}
		for _, value := range lookupValues(field) {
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

func normalizedTagValue(key Key, value string) string {
	if key != TrackNumber && key != DiscNumber {
		return value
	}
	number, _, _ := strings.Cut(value, "/")
	index, err := strconv.ParseUint(strings.TrimSpace(number), 10, 32)
	if err != nil || index == 0 {
		return ""
	}
	return strconv.FormatUint(index, 10)
}

func tagPriority(key Key, scope Scope) int {
	if scope == ScopeAlbum && (key == Album || key == AlbumArtists) {
		return 4
	}
	switch scope {
	case ScopeStream:
		return 3
	case ScopeTrack:
		return 2
	case ScopeFile:
		return 1
	default:
		return 0
	}
}

// Title returns the title, or an empty string.
func (m Metadata) Title() string { return m.First(Title) }

// Artists returns the performers in source order.
func (m Metadata) Artists() []string { return m.Values(Artists) }

// Album returns the album, or an empty string.
func (m Metadata) Album() string { return m.First(Album) }

// AlbumArtists returns the credited album artists in source order.
func (m Metadata) AlbumArtists() []string { return m.Values(AlbumArtists) }

// Genres returns the musical styles in source order.
func (m Metadata) Genres() []string { return m.Values(Genres) }

// Date returns the tagged release or recording date, or an empty string.
func (m Metadata) Date() string { return m.First(Date) }

// TrackNumber returns the positive decimal track number, or an empty string.
func (m Metadata) TrackNumber() string { return m.First(TrackNumber) }

// DiscNumber returns the positive decimal disc number, or an empty string.
func (m Metadata) DiscNumber() string { return m.First(DiscNumber) }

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

// NewArtwork describes an encoded image. The open function must return a
// fresh reader positioned at the start of the same image on each call.
func NewArtwork(mime string, role ArtworkRole, description string, size int64, open func(context.Context) (io.ReadCloser, error)) Artwork {
	return Artwork{
		MIMEType:    mime,
		Role:        role,
		Description: description,
		Size:        size,
		open:        open,
	}
}

// Update describes a metadata snapshot at a presentation frame.
type Update struct {
	// Frame is the zero-based offset at the rate of the accompanying PCM.
	Frame int64
	// Exact reports whether the source identifies the presentation frame precisely.
	Exact    bool
	Metadata Metadata
}
