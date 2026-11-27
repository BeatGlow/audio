package codec

import (
	"context"
	"io"
	"slices"

	"github.com/BeatGlow/audio/internal/tagdata"
)

// TagKey identifies a normalized metadata field.
type TagKey string

const (
	TagTitle       TagKey = "title"
	TagArtist      TagKey = "artist"
	TagAlbum       TagKey = "album"
	TagAlbumArtist TagKey = "album_artist"
	TagNowPlaying  TagKey = "now_playing"
	TagStation     TagKey = "station"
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
	Scope     TagScope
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
	Size        int64
	data        tagdata.Artwork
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
func (m Metadata) First(key TagKey) string {
	field := metadataField(key)
	if field == tagdata.Unmapped {
		return ""
	}
	var first string
	best := -1
	for _, tag := range m.data.Texts {
		priority := tagPriority(field, tag.Scope)
		if tag.Key != field || priority <= best {
			continue
		}
		for _, value := range tag.Values {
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
func (m Metadata) Values(key TagKey) []string {
	field := metadataField(key)
	if field == tagdata.Unmapped {
		return nil
	}
	var values []string
	best := -1
	for _, tag := range m.data.Texts {
		if tag.Key != field {
			continue
		}
		priority := tagPriority(field, tag.Scope)
		if priority < best {
			continue
		}
		for _, value := range tag.Values {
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

func metadataField(key TagKey) tagdata.Key {
	switch key {
	case TagTitle:
		return tagdata.Title
	case TagArtist:
		return tagdata.Artist
	case TagAlbum:
		return tagdata.Album
	case TagAlbumArtist:
		return tagdata.AlbumArtist
	case TagNowPlaying:
		return tagdata.NowPlaying
	case TagStation:
		return tagdata.Station
	default:
		return tagdata.Unmapped
	}
}

func tagPriority(key tagdata.Key, scope tagdata.Scope) int {
	if scope == tagdata.AlbumScope && (key == tagdata.Album || key == tagdata.AlbumArtist) {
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
func (m Metadata) Title() string { return m.First(TagTitle) }

// Artists returns the performers in source order.
func (m Metadata) Artists() []string { return m.Values(TagArtist) }

// Album returns the album, or an empty string.
func (m Metadata) Album() string { return m.First(TagAlbum) }

// AlbumArtists returns the credited album artists in source order.
func (m Metadata) AlbumArtists() []string { return m.Values(TagAlbumArtist) }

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
