package tagdata

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

var commentNames = [...]string{
	tag.Title: "TITLE", tag.Artists: "ARTIST", tag.Album: "ALBUM",
	tag.AlbumArtists: "ALBUMARTIST", tag.Genres: "GENRE", tag.Date: "DATE",
	tag.TrackNumber: "TRACKNUMBER", tag.TrackCount: "TRACKTOTAL",
	tag.DiscNumber: "DISCNUMBER", tag.DiscCount: "DISCTOTAL",
}

// VorbisComments holds a vendor and fields shared by Vorbis-style headers.
type VorbisComments struct {
	Vendor string
	Fields [][2]string
	Size   int
}

// AppendTo appends the little-endian Vorbis comment payload.
func (c VorbisComments) AppendTo(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(c.Vendor)))
	dst = append(dst, c.Vendor...)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(c.Fields)))
	for _, field := range c.Fields {
		dst = binary.LittleEndian.AppendUint32(dst, uint32(len(field[0])+1+len(field[1])))
		dst = append(dst, field[0]...)
		dst = append(dst, '=')
		dst = append(dst, field[1]...)
	}
	return dst
}

// ReservedVorbisField describes a codec-owned field. A nonempty Value must fit
// in the header. Accept recognizes an equivalent value in source metadata.
type ReservedVorbisField struct {
	Name   string
	Value  string
	Accept func(string) bool
}

// VorbisCommentOptions controls strict validation and codec-owned fields.
type VorbisCommentOptions struct {
	Strict   bool
	Reserved []ReservedVorbisField
}

// BuildVorbisComments collects canonical and custom fields after codec-owned values.
func BuildVorbisComments(metadata tag.Metadata, options VorbisCommentOptions) (VorbisComments, error) {
	const vendor = "BeatGlow Audio"
	const maxCommentSize = 1 << 20
	comment := VorbisComments{Vendor: vendor}
	size := 8 + len(vendor)
	appendComment := func(name, value string, required bool) error {
		room := maxCommentSize - size - 5 // Length prefix and the '=' delimiter.
		fits := len(name) <= room && len(value) <= room-len(name) && len(comment.Fields) < maxComments
		if !fits || !utf8.ValidString(value) {
			if options.Strict || required {
				return fmt.Errorf("%w: Vorbis comment %q is too large or invalid UTF-8", audio.ErrUnsupportedEncodeOption, name)
			}
			return nil
		}
		comment.Fields = append(comment.Fields, [2]string{name, value})
		size += 5 + len(name) + len(value)
		return nil
	}
	for _, field := range options.Reserved {
		if field.Value != "" {
			if err := appendComment(field.Name, field.Value, true); err != nil {
				return VorbisComments{}, err
			}
		}
	}
	fields := metadata.SourceTags()
	for index, name := range commentNames {
		if name == "" {
			continue
		}
		key := tag.Key(index)
		switch key {
		case tag.TrackNumber, tag.DiscNumber:
			continue // Preserve the source value, including any combined total.
		case tag.TrackCount, tag.DiscCount:
			// A total already present in a number comment needs no separate field.
			if !slices.ContainsFunc(fields, func(field tag.SourceTag) bool { return field.Key == key }) {
				continue
			}
		}
		for _, value := range metadata.Values(key) {
			if err := appendComment(name, value, false); err != nil {
				return VorbisComments{}, err
			}
		}
	}
	for _, field := range fields {
		native := field.Namespace == "" || strings.EqualFold(field.Namespace, "vorbis")
		if field.Key == tag.TrackNumber || field.Key == tag.DiscNumber {
			name := commentNames[field.Key]
			if native && strings.EqualFold(field.Name, name) {
				name = field.Name
			}
			values := field.Values
			if values == nil {
				values = field.Normalized
			}
			for _, value := range values {
				if err := appendComment(name, value, false); err != nil {
					return VorbisComments{}, err
				}
			}
			continue
		}
		if field.Key > tag.Unknown && int(field.Key) < len(commentNames) && commentNames[field.Key] != "" {
			continue // Already written from the canonical metadata.
		}
		validName := validVorbisName(field.Name)
		reserved := slices.IndexFunc(options.Reserved, func(owned ReservedVorbisField) bool {
			return strings.EqualFold(field.Name, owned.Name)
		})
		for _, value := range field.Values {
			if native && reserved >= 0 {
				if accept := options.Reserved[reserved].Accept; accept != nil && accept(value) {
					continue
				}
			}
			if field.Key == tag.Unknown && native && validName && reserved < 0 {
				if err := appendComment(field.Name, value, false); err != nil {
					return VorbisComments{}, err
				}
			} else if options.Strict && value != "" {
				return VorbisComments{}, fmt.Errorf("%w: Vorbis metadata field %q in namespace %q", audio.ErrUnsupportedEncodeOption, field.Name, field.Namespace)
			}
		}
	}
	comment.Size = size
	return comment, nil
}

func validVorbisName(name string) bool {
	for i := range len(name) {
		if name[i] < 0x20 || name[i] > 0x7e || name[i] == '=' {
			return false
		}
	}
	return name != ""
}
