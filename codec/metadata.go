package codec

import (
	"slices"

	"github.com/BeatGlow/audio/internal/tagdata"
)

type (
	// TagKey identifies a normalized metadata field.
	TagKey = tagdata.Key
	// TagScope identifies the part of the source a tag describes.
	TagScope = tagdata.Scope
	// SourceTag retains a text value in its native namespace.
	SourceTag = tagdata.SourceTag
	// Artwork gives access to an original encoded image.
	Artwork = tagdata.Artwork
	// ArtworkRole identifies how the source classified an image.
	ArtworkRole = tagdata.ArtworkRole
)

const (
	TagTitle       = tagdata.Title
	TagArtist      = tagdata.Artist
	TagAlbum       = tagdata.Album
	TagAlbumArtist = tagdata.AlbumArtist
	TagNowPlaying  = tagdata.NowPlaying
	TagStation     = tagdata.Station

	TagScopeFile   = tagdata.File
	TagScopeTrack  = tagdata.SelectedTrack
	TagScopeAlbum  = tagdata.AlbumScope
	TagScopeStream = tagdata.Stream

	ArtworkOther = tagdata.Other
	ArtworkFront = tagdata.FrontCover
	ArtworkBack  = tagdata.BackCover
)

// Metadata is a snapshot of the tags and artwork associated with audio.
// Its zero value represents an audio source with no reported metadata.
type Metadata struct {
	data tagdata.Result
}

// First returns the first nonempty value for key, or an empty string.
func (m Metadata) First(key TagKey) string {
	var first string
	best := -1
	for _, tag := range m.data.Texts {
		if tag.Key != key || key == "" || tagPriority(key, tag.Scope) <= best {
			continue
		}
		for _, value := range tag.Values {
			if value != "" {
				first, best = value, tagPriority(key, tag.Scope)
				break
			}
		}
	}
	return first
}

// Values returns nonempty values at the most specific scope, in source order.
// The returned slice belongs to the caller.
func (m Metadata) Values(key TagKey) []string {
	var values []string
	best := -1
	for _, tag := range m.data.Texts {
		if tag.Key != key || key == "" {
			continue
		}
		priority := tagPriority(key, tag.Scope)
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

func tagPriority(key TagKey, scope TagScope) int {
	if scope == TagScopeAlbum && (key == TagAlbum || key == TagAlbumArtist) {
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
		tags[i] = entry.SourceTag
		tags[i].Values = slices.Clone(entry.Values)
	}
	return tags
}

// Artwork returns descriptions of the embedded images in source order.
func (m Metadata) Artwork() []Artwork { return slices.Clone(m.data.Pictures) }
