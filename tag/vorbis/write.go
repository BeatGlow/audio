package vorbis

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	// DefaultVendor is the vendor string Encode writes.
	DefaultVendor = "BeatGlow Audio"

	maxTextSize = 1 << 20 // Fields other than pictures.

	// DefaultLimit bounds a payload that carries pictures. The Ogg reader
	// takes packets up to 4 MiB.
	DefaultLimit = 4<<20 - 1<<10
)

var commentNames = [...]string{
	tag.Title: "TITLE", tag.Artists: "ARTIST", tag.Album: "ALBUM",
	tag.AlbumArtists: "ALBUMARTIST", tag.Genres: "GENRE", tag.Date: "DATE",
	tag.TrackNumber: "TRACKNUMBER", tag.TrackCount: "TRACKTOTAL",
	tag.DiscNumber: "DISCNUMBER", tag.DiscCount: "DISCTOTAL",

	// Picard tag mapping, Vorbis column. MUSICBRAINZ_TRACKID is the recording.
	tag.Composers: "COMPOSER", tag.Performers: "PERFORMER", tag.Conductors: "CONDUCTOR",
	tag.SortTitle: "TITLESORT", tag.SortArtist: "ARTISTSORT", tag.SortAlbumArtist: "ALBUMARTISTSORT",
	tag.Compilation: "COMPILATION", tag.OriginalDate: "ORIGINALDATE", tag.DiscSubtitle: "DISCSUBTITLE",
	tag.Labels: "LABEL", tag.CatalogNumbers: "CATALOGNUMBER", tag.Comment: "COMMENT",
	tag.MusicBrainzTrackID:        "MUSICBRAINZ_RELEASETRACKID",
	tag.MusicBrainzRecordingID:    "MUSICBRAINZ_TRACKID",
	tag.MusicBrainzReleaseID:      "MUSICBRAINZ_ALBUMID",
	tag.MusicBrainzReleaseGroupID: "MUSICBRAINZ_RELEASEGROUPID",
	tag.MusicBrainzArtistIDs:      "MUSICBRAINZ_ARTISTID",
	tag.MusicBrainzAlbumArtistIDs: "MUSICBRAINZ_ALBUMARTISTID",
	tag.BPM:                       "BPM", tag.InitialKey: "KEY",
}

// ReservedField describes a field the caller owns, such as a channel mask. A
// nonempty Value is written first and must fit. Accept recognizes an
// equivalent value in the source metadata, which is then not repeated. Other
// source fields with this name are dropped, or fail in strict mode.
type ReservedField struct {
	Name   string
	Value  string
	Accept func(string) bool
}

// Options controls Encode. The zero value writes every field and picture
// that fits and drops the rest.
type Options struct {
	// Strict fails with media.ErrUnsupportedOption on metadata the
	// comments cannot hold, instead of dropping it.
	Strict bool

	// Vendor is the vendor string. The default is DefaultVendor.
	Vendor string

	// NoArtwork leaves pictures out, for a header that must stay small.
	NoArtwork bool

	// Limit bounds the payload size when pictures are written. The default
	// is DefaultLimit. Text fields keep their own bound of 1 MiB.
	Limit int

	// Reserved lists fields written ahead of the metadata. The picture
	// field is always reserved.
	Reserved []ReservedField
}

// Encode builds a comment payload from the metadata: the canonical fields
// first, then the other native fields, then one picture field per image.
// The result has no packet signature. See EncodeVorbis and EncodeOpus.
//
// An image is read through its Open method, so the context bounds the read.
// An image that is empty, is not an image/ type, has a size that differs from
// its declared size, or does not fit the limit is dropped, or fails in strict
// mode.
//
// The ReplayGain of the metadata is written as REPLAYGAIN_* fields. See
// EncodeOpus for Opus.
func Encode(ctx context.Context, m tag.Metadata, o Options) ([]byte, error) {
	return encode(ctx, m, o, false)
}

func encode(ctx context.Context, m tag.Metadata, o Options, opus bool) ([]byte, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	c, err := build(m, o, opus)
	if err != nil {
		return nil, err
	}
	if !o.NoArtwork {
		if err := c.addPictures(ctx, m.Artwork(), o); err != nil {
			return nil, err
		}
	}
	return c.appendTo(make([]byte, 0, c.size)), nil
}

// EncodeVorbis builds a complete Vorbis comment header packet, with its
// signature and framing bit.
func EncodeVorbis(ctx context.Context, m tag.Metadata, o Options) ([]byte, error) {
	payload, err := Encode(ctx, m, o)
	if err != nil {
		return nil, err
	}
	packet := make([]byte, 0, len(vorbisPrefix)+len(payload)+1)
	packet = append(append(packet, vorbisPrefix...), payload...)
	return append(packet, 1), nil
}

// EncodeOpus builds a complete Opus comment header packet, with its
// signature.
//
// RFC 7845 section 5.2.1 gives Opus R128_TRACK_GAIN and R128_ALBUM_GAIN
// fields, Q7.8 integers relative to -23 LUFS, and says the comments should
// not carry REPLAYGAIN fields. The track and album gain of the metadata is
// written as R128 fields and no REPLAYGAIN field is written. Opus has no
// field for a peak, so a peak is dropped, or fails in strict mode.
func EncodeOpus(ctx context.Context, m tag.Metadata, o Options) ([]byte, error) {
	payload, err := encode(ctx, m, o, true)
	if err != nil {
		return nil, err
	}
	packet := make([]byte, 0, len(opusPrefix)+len(payload))
	return append(append(packet, opusPrefix...), payload...), nil
}

type comments struct {
	vendor string
	fields [][2]string
	size   int
}

func (c *comments) appendTo(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(c.vendor)))
	dst = append(dst, c.vendor...)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(c.fields)))
	for _, field := range c.fields {
		dst = binary.LittleEndian.AppendUint32(dst, uint32(len(field[0])+1+len(field[1])))
		dst = append(dst, field[0]...)
		dst = append(dst, '=')
		dst = append(dst, field[1]...)
	}
	return dst
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", media.ErrUnsupportedOption, fmt.Sprintf(format, args...))
}

// build collects the canonical and custom text fields after the reserved
// values.
func build(m tag.Metadata, o Options, opus bool) (*comments, error) {
	vendor := o.Vendor
	if vendor == "" {
		vendor = DefaultVendor
	}
	reserved := append(slices.Clone(o.Reserved), ReservedField{Name: PictureField})
	c := &comments{vendor: vendor}
	c.size = 8 + len(vendor)
	appendComment := func(name, value string, required bool) error {
		room := maxTextSize - c.size - 5 // Length prefix and the '=' delimiter.
		fits := len(name) <= room && len(value) <= room-len(name) && len(c.fields) < tagdata.MaxVorbisComments
		if !fits || !utf8.ValidString(value) {
			if o.Strict || required {
				return unsupported("Vorbis comment %q is too large or invalid UTF-8", name)
			}
			return nil
		}
		c.fields = append(c.fields, [2]string{name, value})
		c.size += 5 + len(name) + len(value)
		return nil
	}
	for _, field := range reserved {
		if field.Value != "" {
			if err := appendComment(field.Name, field.Value, true); err != nil {
				return nil, err
			}
		}
	}
	fields := m.SourceTags()
	gain := m.ReplayGain()
	var gainFields []tagdata.ReplayGainField
	if opus {
		if o.Strict && tagdata.HasReplayGainPeak(gain) {
			return nil, unsupported("Opus has no field for a ReplayGain peak")
		}
		gainFields = tagdata.R128Fields(gain)
	} else {
		gainFields = tagdata.ReplayGainFields(gain)
	}
	for _, field := range gainFields {
		if err := appendComment(field.Name, field.Value, false); err != nil {
			return nil, err
		}
	}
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
		for _, value := range m.Values(key) {
			if err := appendComment(name, value, false); err != nil {
				return nil, err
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
					return nil, err
				}
			}
			continue
		}
		if tagdata.IsReplayGainKey(field.Key) {
			continue // Written from the typed gain.
		}
		if field.Key > tag.Unknown && int(field.Key) < len(commentNames) && commentNames[field.Key] != "" {
			continue // Already written from the canonical metadata.
		}
		validName := validName(field.Name)
		owned := slices.IndexFunc(reserved, func(r ReservedField) bool {
			return strings.EqualFold(field.Name, r.Name)
		})
		for _, value := range field.Values {
			if native && owned >= 0 {
				if accept := reserved[owned].Accept; accept != nil && accept(value) {
					continue
				}
			}
			if field.Key == tag.Unknown && native && validName && owned < 0 {
				if err := appendComment(field.Name, value, false); err != nil {
					return nil, err
				}
			} else if o.Strict && value != "" {
				return nil, unsupported("Vorbis metadata field %q in namespace %q", field.Name, field.Namespace)
			}
		}
	}
	return c, nil
}

func validName(name string) bool {
	for i := range len(name) {
		if name[i] < 0x20 || name[i] > 0x7e || name[i] == '=' {
			return false
		}
	}
	return name != ""
}

// addPictures appends one METADATA_BLOCK_PICTURE field per usable image.
func (c *comments) addPictures(ctx context.Context, artwork []tag.Artwork, o Options) error {
	limit := o.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	for _, art := range artwork {
		// The field holds the block in base64, which takes 4 bytes for 3,
		// after the field header.
		room := (limit - c.size - 8 - len(PictureField)) / 4 * 3
		overhead := 32 + len(art.MIMEType) + len(art.Description)
		if !validPicture(art) || len(c.fields) >= tagdata.MaxVorbisComments || art.Size > int64(room-overhead) {
			if o.Strict {
				return unsupported("Vorbis artwork with MIME type %q", art.MIMEType)
			}
			continue
		}
		block, err := pictureBlock(ctx, art, int64(room-overhead))
		if err != nil {
			return err
		}
		if block == nil {
			if o.Strict {
				return unsupported("Vorbis artwork is empty or too large")
			}
			continue
		}
		value := base64.StdEncoding.EncodeToString(block)
		c.fields = append(c.fields, [2]string{PictureField, value})
		c.size += 5 + len(PictureField) + len(value)
	}
	return nil
}

func validPicture(art tag.Artwork) bool {
	return art.Size >= -1 && art.Size != 0 &&
		len(art.MIMEType) > len("image/") && len(art.MIMEType) <= maxPictureText &&
		strings.HasPrefix(art.MIMEType, "image/") && printableASCII(art.MIMEType) &&
		len(art.Description) <= maxPictureText && utf8.ValidString(art.Description) &&
		(art.Role == tag.ArtworkOther || art.Role == tag.ArtworkFront || art.Role == tag.ArtworkBack)
}

func printableASCII(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return s != ""
}

// pictureBlock reads the image into a FLAC picture block. It returns nil
// when the image is empty or longer than limit.
func pictureBlock(ctx context.Context, art tag.Artwork, limit int64) ([]byte, error) {
	r, err := art.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("vorbis: open artwork: %w", err)
	}
	var role uint32
	switch art.Role {
	case tag.ArtworkFront:
		role = pictureFront
	case tag.ArtworkBack:
		role = pictureBack
	}
	head := binary.BigEndian.AppendUint32(nil, role)
	head = binary.BigEndian.AppendUint32(head, uint32(len(art.MIMEType)))
	head = append(head, art.MIMEType...)
	head = binary.BigEndian.AppendUint32(head, uint32(len(art.Description)))
	head = append(head, art.Description...)
	// Width, height, depth and palette size are unknown.
	head = append(head, make([]byte, 16)...)
	head = binary.BigEndian.AppendUint32(head, 0) // The image length, set below.

	capacity := len(head) + bytes.MinRead
	if art.Size >= 0 {
		capacity = len(head) + int(art.Size) + 1
	}
	block := bytes.NewBuffer(make([]byte, 0, capacity))
	block.Write(head)
	_, readErr := block.ReadFrom(io.LimitReader(r, limit+1))
	if err := errors.Join(readErr, r.Close()); err != nil {
		return nil, fmt.Errorf("vorbis: read artwork: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := block.Bytes()
	size := int64(len(out) - len(head))
	if art.Size >= 0 && size != art.Size {
		return nil, fmt.Errorf("vorbis: artwork size differs from declared %d bytes", art.Size)
	}
	if size == 0 || size > limit {
		return nil, nil
	}
	binary.BigEndian.PutUint32(out[len(head)-4:len(head)], uint32(size))
	return out, nil
}
