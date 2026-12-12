package tag

import (
	"context"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio"
)

// ErrNilContext reports that opening artwork requires a non-nil context. It is
// the same value as [audio.ErrNilContext].
var ErrNilContext = audio.ErrNilContext

// Scope identifies the part of the source a tag describes.
type Scope uint8

const (
	ScopeFile   Scope = iota // Whole file or container.
	ScopeTrack               // Selected audio track.
	ScopeAlbum               // Containing album.
	ScopeStream              // Live stream.
)

// SourceTag retains a text value in its native namespace.
type SourceTag struct {
	Namespace  string
	Name       string
	Qualifier  string
	Values     []string
	Language   string
	Locale     uint32 // Native locale indicator, if present.
	Scope      Scope
	Key        Key      // Canonical field, or Unknown.
	Normalized []string // Decoded values when they differ from Values.
}

// ArtworkRole identifies how the source classified an image.
type ArtworkRole uint8

const (
	ArtworkOther ArtworkRole = iota // Unspecified or different role.
	ArtworkFront                    // Front cover.
	ArtworkBack                     // Back cover.
)

// Artwork gives access to an original encoded image.
type Artwork struct {
	MIMEType    string
	Role        ArtworkRole
	Description string
	Size        int64 // Encoded byte count, or -1 when unknown.
	open        func(context.Context) (io.ReadCloser, error)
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
	layers  []int
}

// WithFallback combines two metadata snapshots. The primary snapshot's
// values win at the same scope. SourceTags and Artwork retain both sources.
func WithFallback(primary, fallback Metadata) Metadata {
	if len(fallback.texts) == 0 && len(fallback.artwork) == 0 {
		return primary
	}
	if len(primary.texts) == 0 && len(primary.artwork) == 0 {
		return fallback
	}
	out := Metadata{
		texts:   slices.Concat(primary.texts, fallback.texts),
		artwork: slices.Concat(primary.artwork, fallback.artwork),
		layers:  make([]int, len(primary.texts)+len(fallback.texts)),
	}
	copy(out.layers, primary.layers)
	offset := 1
	if len(primary.layers) != 0 {
		offset += primary.layers[len(primary.layers)-1]
	}
	for i := range fallback.texts {
		layer := offset
		if len(fallback.layers) != 0 {
			layer += fallback.layers[i]
		}
		out.layers[len(primary.texts)+i] = layer
	}
	return out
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
	if first == "" {
		return m.totalFromNumber(key)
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
	best, bestLayer := -1, 0
	for i, field := range m.texts {
		if field.Key != key {
			continue
		}
		priority := tagPriority(key, field.Scope)
		layer := 0
		if len(m.layers) != 0 {
			layer = m.layers[i]
		}
		if priority < best || priority == best && layer > bestLayer {
			continue
		}
		for _, value := range lookupValues(field) {
			value = normalizedTagValue(key, value)
			if value == "" {
				continue
			}
			if priority > best {
				values, best, bestLayer = values[:0], priority, layer
			}
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		if total := m.totalFromNumber(key); total != "" {
			return []string{total}
		}
	}
	return values
}

func normalizedTagValue(key Key, value string) string {
	switch key {
	case TrackNumber, DiscNumber, TrackCount, DiscCount:
		number, _, _ := strings.Cut(value, "/")
		return positiveDecimal(number)
	default:
		return value
	}
}

func positiveDecimal(number string) string {
	index, err := strconv.ParseUint(strings.TrimSpace(number), 10, 32)
	if err != nil || index == 0 {
		return ""
	}
	return strconv.FormatUint(index, 10)
}

// Vorbis comments and ID3 frames can pair a position with a total in one value.
// Keep the original field intact and expose the total as a fallback lookup.
func (m Metadata) totalFromNumber(key Key) string {
	var numberKey Key
	switch key {
	case TrackCount:
		numberKey = TrackNumber
	case DiscCount:
		numberKey = DiscNumber
	default:
		return ""
	}

	var total string
	best := -1
	for _, field := range m.texts {
		priority := tagPriority(numberKey, field.Scope)
		if field.Key != numberKey || priority <= best {
			continue
		}
		values := lookupValues(field)
		for i, value := range values {
			position, count, _ := strings.Cut(value, "/")
			position = positiveDecimal(position)
			if position == "" {
				continue
			}
			total, best = "", priority
			if strings.EqualFold(field.Namespace, "vorbis") || strings.EqualFold(field.Namespace, "id3") {
				total = positiveDecimal(count)
				if total == "" && field.Normalized != nil && len(values) == len(field.Values) {
					rawPosition, rawCount, _ := strings.Cut(field.Values[i], "/")
					if positiveDecimal(rawPosition) == position {
						total = positiveDecimal(rawCount)
					}
				}
			}
			break
		}
	}
	return total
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

// TrackNumber returns the track position, or zero when unknown.
func (m Metadata) TrackNumber() int { return m.count(TrackNumber) }

// TrackCount returns the reported audio track count, or zero when unknown.
func (m Metadata) TrackCount() int { return m.count(TrackCount) }

// DiscNumber returns the disc position, or zero when unknown.
func (m Metadata) DiscNumber() int { return m.count(DiscNumber) }

// DiscCount returns the reported disc count, or zero when unknown.
func (m Metadata) DiscCount() int { return m.count(DiscCount) }

func (m Metadata) count(key Key) int {
	count, err := strconv.Atoi(m.First(key))
	if err != nil {
		return 0
	}
	return count
}

// Composers returns the composers of the work.
func (m Metadata) Composers() []string { return m.Values(Composers) }

// Performers returns the performers, each with its instrument or role when
// the source gives one.
func (m Metadata) Performers() []string { return m.Values(Performers) }

// Conductors returns the conductors.
func (m Metadata) Conductors() []string { return m.Values(Conductors) }

// SortTitle returns the title as it sorts.
func (m Metadata) SortTitle() string { return m.First(SortTitle) }

// SortArtist returns the artist as it sorts.
func (m Metadata) SortArtist() string { return m.First(SortArtist) }

// SortAlbumArtist returns the album artist as it sorts.
func (m Metadata) SortAlbumArtist() string { return m.First(SortAlbumArtist) }

// Compilation reports whether the source marks the release as a compilation.
func (m Metadata) Compilation() bool {
	v := strings.TrimSpace(m.First(Compilation))
	return v != "" && v != "0" && !strings.EqualFold(v, "false") && !strings.EqualFold(v, "no")
}

// OriginalDate returns the date of the original release.
func (m Metadata) OriginalDate() string { return m.First(OriginalDate) }

// DiscSubtitle returns the title of the disc.
func (m Metadata) DiscSubtitle() string { return m.First(DiscSubtitle) }

// Labels returns the record labels.
func (m Metadata) Labels() []string { return m.Values(Labels) }

// CatalogNumbers returns the catalog numbers.
func (m Metadata) CatalogNumbers() []string { return m.Values(CatalogNumbers) }

// Comment returns the first comment.
func (m Metadata) Comment() string { return m.First(Comment) }

// MusicBrainzTrackID returns the MusicBrainz release track ID.
func (m Metadata) MusicBrainzTrackID() string { return m.First(MusicBrainzTrackID) }

// MusicBrainzRecordingID returns the MusicBrainz recording ID.
func (m Metadata) MusicBrainzRecordingID() string { return m.First(MusicBrainzRecordingID) }

// MusicBrainzReleaseID returns the MusicBrainz release ID.
func (m Metadata) MusicBrainzReleaseID() string { return m.First(MusicBrainzReleaseID) }

// MusicBrainzReleaseGroupID returns the MusicBrainz release group ID.
func (m Metadata) MusicBrainzReleaseGroupID() string { return m.First(MusicBrainzReleaseGroupID) }

// MusicBrainzArtistIDs returns the MusicBrainz IDs of the recording's artists.
func (m Metadata) MusicBrainzArtistIDs() []string { return m.Values(MusicBrainzArtistIDs) }

// MusicBrainzAlbumArtistIDs returns the MusicBrainz IDs of the release's
// artists.
func (m Metadata) MusicBrainzAlbumArtistIDs() []string { return m.Values(MusicBrainzAlbumArtistIDs) }

// BPM returns the tempo in beats per minute, or 0 when it is absent or not a
// positive number.
func (m Metadata) BPM() float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(m.First(BPM)), 64)
	if err != nil || !(v > 0) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// InitialKey returns the musical key at the start of the recording.
func (m Metadata) InitialKey() string { return m.First(InitialKey) }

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
	Frame    int64    // Zero-based offset at the accompanying PCM rate.
	Exact    bool     // Whether the presentation frame is precise.
	Metadata Metadata // Snapshot at Frame.
}
