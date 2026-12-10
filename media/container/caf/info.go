package caf

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// infoNamespace is the namespace of tags read from the info chunk.
const infoNamespace = "caf"

// maxInfoEntries bounds the entries read from one info chunk.
const maxInfoEntries = 4096

// infoKeys maps the info chunk keys of the specification, in lower case, to
// canonical fields. Other keys stay as source tags.
var infoKeys = map[string]tag.Key{
	"title":         tag.Title,
	"artist":        tag.Artists,
	"album":         tag.Album,
	"album artist":  tag.AlbumArtists,
	"genre":         tag.Genres,
	"recorded date": tag.Date,
	"year":          tag.Date,
	"track number":  tag.TrackNumber,
	"disc number":   tag.DiscNumber,
}

// technicalKeys are info keys that describe the audio of a file, which a
// copy of the tags does not share.
var technicalKeys = map[string]bool{
	"approximate duration in seconds": true,
	"source bit depth":                true,
	"nominal bit rate":                true,
	"source encoder":                  true,
	"encoding application":            true,
}

// parseInfo reads the info chunk: an entry count and that many pairs of
// null-terminated UTF-8 strings. A damaged chunk keeps the pairs read before
// the damage.
func parseInfo(b []byte) tag.Metadata {
	if len(b) < 4 {
		return tag.Metadata{}
	}
	count := min(binary.BigEndian.Uint32(b), maxInfoEntries)
	rest := b[4:]
	var fields []tag.SourceTag
	next := func() (string, bool) {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return "", false
		}
		s := string(rest[:end])
		rest = rest[end+1:]
		return s, utf8.ValidString(s)
	}
	for range count {
		key, ok := next()
		if !ok {
			break
		}
		value, ok := next()
		if !ok {
			break
		}
		if key == "" || value == "" {
			continue
		}
		canonical := infoKeys[strings.ToLower(key)]
		fields = append(fields, tag.SourceTag{
			Namespace: infoNamespace,
			Name:      key,
			Values:    []string{value},
			Scope:     tag.ScopeFile,
			Key:       canonical,
		})
		// "3/12" is a position and a total.
		if total, ok := positionTotal(canonical, value); ok {
			fields = append(fields, total)
		}
	}
	return tag.NewMetadata(fields, nil)
}

// positionTotal splits the total off a track or disc number such as "3/12".
func positionTotal(key tag.Key, value string) (tag.SourceTag, bool) {
	var totalKey tag.Key
	switch key {
	case tag.TrackNumber:
		totalKey = tag.TrackCount
	case tag.DiscNumber:
		totalKey = tag.DiscCount
	default:
		return tag.SourceTag{}, false
	}
	_, total, found := strings.Cut(value, "/")
	if !found || strings.TrimSpace(total) == "" {
		return tag.SourceTag{}, false
	}
	return tag.SourceTag{
		Namespace: infoNamespace,
		Name:      infoNames[key],
		Qualifier: "total",
		Values:    []string{strings.TrimSpace(total)},
		Scope:     tag.ScopeFile,
		Key:       totalKey,
	}, true
}

var infoNames = map[tag.Key]string{tag.TrackNumber: "track number", tag.DiscNumber: "disc number"}

// buildInfo returns the info chunk body for the metadata, or nil when there
// is nothing to write. Several values of one field are joined with "; ".
// Artwork has no place in a CAF file, so strict mode rejects it.
func buildInfo(ctx context.Context, m tag.Metadata, strict bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strict && len(m.Artwork()) != 0 {
		return nil, fmt.Errorf("caf: %w: artwork", media.ErrUnsupportedOption)
	}
	type entry struct{ key, value string }
	var entries []entry
	add := func(key string, values ...string) {
		values = removeEmpty(values)
		if len(values) != 0 {
			entries = append(entries, entry{key, strings.Join(values, "; ")})
		}
	}
	add("title", m.First(tag.Title))
	add("artist", m.Values(tag.Artists)...)
	add("album", m.First(tag.Album))
	add("album artist", m.Values(tag.AlbumArtists)...)
	add("genre", m.Values(tag.Genres)...)
	add("recorded date", m.First(tag.Date))
	number := m.First(tag.TrackNumber)
	if number != "" && m.TrackCount() > 0 {
		number = fmt.Sprintf("%s/%d", number, m.TrackCount())
	}
	add("track number", number)
	number = m.First(tag.DiscNumber)
	if number != "" && m.DiscCount() > 0 {
		number = fmt.Sprintf("%s/%d", number, m.DiscCount())
	}
	add("disc number", number)
	// Tags read from a CAF file that have no canonical field, except the
	// ones that describe the audio of the file they came from.
	for _, field := range m.SourceTags() {
		if field.Namespace != infoNamespace || field.Key != tag.Unknown || technicalKeys[strings.ToLower(field.Name)] {
			continue
		}
		add(field.Name, field.Values...)
	}
	// A key appears once.
	seen := make(map[string]bool)
	var out []byte
	count := 0
	for _, e := range entries {
		key := strings.ToLower(e.key)
		if seen[key] || strings.ContainsRune(e.key, 0) || strings.ContainsRune(e.value, 0) {
			continue
		}
		seen[key] = true
		out = append(out, e.key...)
		out = append(out, 0)
		out = append(out, e.value...)
		out = append(out, 0)
		count++
	}
	if count == 0 {
		return nil, nil
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(count)), out...), nil
}

func removeEmpty(values []string) []string {
	var out []string
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
