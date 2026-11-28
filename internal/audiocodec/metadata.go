package audiocodec

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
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
	data tagdata.Artwork
}

// Open returns an independent reader for the original encoded image.
func (a Artwork) Open(ctx context.Context) (io.ReadCloser, error) {
	return a.data.Open(ctx)
}

// Metadata is a snapshot of the tags and artwork associated with audio.
// Its zero value represents an audio source with no reported metadata.
type Metadata struct {
	data tagdata.Result
}

// First returns the first nonempty value for key, or an empty string.
func (m Metadata) First(key tag.Key) string {
	if key == tag.Unknown {
		return ""
	}
	var first string
	best := -1
	for _, tag := range m.data.Texts {
		priority := tagPriority(key, tag.Scope)
		if tag.Key != key || priority <= best {
			continue
		}
		for _, value := range tag.LookupValues() {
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
	for _, tag := range m.data.Texts {
		if tag.Key != key {
			continue
		}
		priority := tagPriority(key, tag.Scope)
		if priority < best {
			continue
		}
		for _, value := range tag.LookupValues() {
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

func tagPriority(key tag.Key, scope tagdata.Scope) int {
	if scope == tagdata.AlbumScope && (key == tag.Album || key == tag.AlbumArtists) {
		return 4
	}
	switch scope {
	case tagdata.Stream:
		return 3
	case tagdata.SelectedTrack:
		return 2
	case tagdata.File:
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
func (m Metadata) SourceTags() []SourceTag {
	if len(m.data.Texts) == 0 {
		return nil
	}
	tags := make([]SourceTag, len(m.data.Texts))
	for i, entry := range m.data.Texts {
		tags[i] = SourceTag{
			Namespace: entry.Namespace, Name: entry.Name, Qualifier: entry.Qualifier,
			Values: slices.Clone(entry.Values), Language: entry.Language, Scope: publicTagScope(entry.Scope),
			Locale: entry.Locale,
		}
	}
	return tags
}

// Artwork returns descriptions of the embedded images in source order.
func (m Metadata) Artwork() []Artwork {
	if len(m.data.Pictures) == 0 {
		return nil
	}
	result := make([]Artwork, len(m.data.Pictures))
	for i, picture := range m.data.Pictures {
		role := ArtworkOther
		switch picture.Role {
		case tagdata.FrontCover:
			role = ArtworkFront
		case tagdata.BackCover:
			role = ArtworkBack
		}
		result[i] = Artwork{
			MIMEType: picture.MIMEType, Role: role, Description: picture.Description,
			Size: picture.Size, data: picture,
		}
	}
	return result
}

func publicTagScope(scope tagdata.Scope) TagScope {
	switch scope {
	case tagdata.SelectedTrack:
		return TagScopeTrack
	case tagdata.AlbumScope:
		return TagScopeAlbum
	case tagdata.Stream:
		return TagScopeStream
	default:
		return TagScopeFile
	}
}
