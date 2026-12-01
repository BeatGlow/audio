package bitstream

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	apeFooterBytes = 32
	apeID3v1Bytes  = 128
)

type apeTrailer struct {
	start       int64
	itemsOffset int64
	itemsBytes  int64
	items       uint32
	version     uint32
	id3v1       []byte
}

func findAPETrailer(file io.ReaderAt, size int64) (apeTrailer, error) {
	trailer := apeTrailer{start: size}
	var footer [apeFooterBytes]byte
	if size < apeFooterBytes {
		return trailer, nil
	}
	end := size
	if err := apeReadAt(file, footer[:], end-apeFooterBytes); err != nil {
		return trailer, err
	}
	if string(footer[:8]) != "APETAGEX" && size >= apeID3v1Bytes {
		var signature [3]byte
		if err := apeReadAt(file, signature[:], end-apeID3v1Bytes); err != nil {
			return trailer, err
		}
		if string(signature[:]) == "TAG" {
			end -= apeID3v1Bytes
			trailer.start = end
			trailer.id3v1 = make([]byte, apeID3v1Bytes)
			if err := apeReadAt(file, trailer.id3v1, end); err != nil {
				return trailer, err
			}
			if end < apeFooterBytes {
				return trailer, nil
			}
			if err := apeReadAt(file, footer[:], end-apeFooterBytes); err != nil {
				return trailer, err
			}
		}
	}
	le := binary.LittleEndian
	version := le.Uint32(footer[8:])
	if string(footer[:8]) != "APETAGEX" || version != 1000 && version != 2000 {
		return trailer, nil
	}

	const maxTagBytes = 16 << 20
	tagBytes := int64(le.Uint32(footer[12:]))
	items := le.Uint32(footer[16:])
	flags := le.Uint32(footer[20:])
	// Some vendor builds set the footer-absent bit on a present footer.
	if tagBytes < apeFooterBytes || tagBytes > min(end, maxTagBytes) ||
		items > 4096 || version == 2000 && flags&(1<<29) != 0 {
		return trailer, errors.New("invalid APE tag footer")
	}
	trailer.start = end - tagBytes
	trailer.itemsOffset = trailer.start
	trailer.itemsBytes = tagBytes - apeFooterBytes
	trailer.items = items
	trailer.version = version
	if version == 2000 && flags>>31 != 0 && trailer.start >= apeFooterBytes {
		var signature [8]byte
		if err := apeReadAt(file, signature[:], trailer.start-apeFooterBytes); err != nil {
			return trailer, err
		}
		if string(signature[:]) == "APETAGEX" {
			trailer.start -= apeFooterBytes
		}
	}
	return trailer, nil
}

// ReadTags scans the APE and ID3v1 trailers without decoding PCM.
func ReadTags(file io.ReaderAt, size int64) (tagdata.Result, error) {
	var result tagdata.Result
	trailer, err := findAPETrailer(file, size)
	if err != nil {
		return result, err
	}
	if trailer.items == 0 {
		appendAPEID3v1(&result, trailer.id3v1)
		return result, nil
	}
	data := make([]byte, trailer.itemsBytes)
	if err := apeReadAt(file, data, trailer.itemsOffset); err != nil {
		return result, err
	}

	le := binary.LittleEndian
	for range trailer.items {
		if len(data) < 8 {
			return result, io.ErrUnexpectedEOF
		}
		length := int64(le.Uint32(data))
		itemFlags := le.Uint32(data[4:])
		name, rest, found := bytes.Cut(data[8:], []byte{0})
		if !found || length > int64(len(rest)) {
			return result, io.ErrUnexpectedEOF
		}
		if !validAPEKey(name) {
			return result, errors.New("invalid APE tag key")
		}
		value := rest[:length]
		valueOffset := trailer.itemsOffset + trailer.itemsBytes - int64(len(rest))
		data = rest[length:]
		key := string(name)
		if trailer.version == 2000 && itemFlags&6 == 2 {
			if art, ok := apeArtwork(file, key, value, valueOffset); ok {
				result.Pictures = append(result.Pictures, art)
			}
			continue
		}
		if trailer.version == 2000 && itemFlags&6 != 0 || len(value) > 1<<20 {
			continue
		}
		namespace, text := "apev2", string(value)
		if trailer.version == 1000 {
			namespace, text = "apev1", apeLatin1(value)
		}
		if !utf8.ValidString(text) {
			continue
		}
		var values []string
		for part := range strings.SplitSeq(text, "\x00") {
			if part != "" {
				values = append(values, part)
			}
		}
		if len(values) != 0 {
			result.Texts = append(result.Texts, tagdata.Text{
				SourceTag: tagdata.SourceTag{Namespace: namespace, Name: key, Values: values},
				Key:       apeTagKey(key),
			})
		}
	}
	appendAPEID3v1(&result, trailer.id3v1)
	return result, nil
}

func apeArtwork(file io.ReaderAt, key string, value []byte, offset int64) (tagdata.Artwork, bool) {
	var role tagdata.ArtworkRole
	switch strings.ToLower(key) {
	case "cover art (front)":
		role = tagdata.FrontCover
	case "cover art (back)":
		role = tagdata.BackCover
	default:
		return tagdata.Artwork{}, false
	}
	name, picture, found := bytes.Cut(value, []byte{0})
	if !found || len(picture) == 0 {
		return tagdata.Artwork{}, false
	}
	mime := http.DetectContentType(picture)
	if !strings.HasPrefix(mime, "image/") {
		return tagdata.Artwork{}, false
	}
	return tagdata.NewArtwork(file, offset+int64(len(name))+1, int64(len(picture)), mime, role, string(name)), true
}

func appendAPEID3v1(result *tagdata.Result, data []byte) {
	if len(data) != apeID3v1Bytes {
		return
	}
	type id3Field struct {
		key  tag.Key
		name string
		text string
	}
	fields := []id3Field{
		{key: tag.Title, name: "TITLE", text: apeID3Text(data[3:33])},
		{key: tag.Artists, name: "ARTIST", text: apeID3Text(data[33:63])},
		{key: tag.Album, name: "ALBUM", text: apeID3Text(data[63:93])},
		{key: tag.Date, name: "YEAR", text: apeID3Text(data[93:97])},
		{key: tag.Genres, name: "GENRE", text: tagdata.ID3GenreName(uint64(data[127]))},
	}
	if data[125] == 0 && data[126] != 0 {
		fields = append(fields, id3Field{key: tag.TrackNumber, name: "TRACK", text: strconv.Itoa(int(data[126]))})
	}
	for _, field := range fields {
		if field.text == "" || slices.ContainsFunc(result.Texts, func(t tagdata.Text) bool { return t.Key == field.key }) {
			continue
		}
		result.Texts = append(result.Texts, tagdata.Text{
			SourceTag: tagdata.SourceTag{Namespace: "id3v1", Name: field.name, Values: []string{field.text}},
			Key:       field.key,
		})
	}
}

func apeID3Text(value []byte) string {
	text, _, _ := bytes.Cut(value, []byte{0})
	return strings.TrimSpace(apeLatin1(text))
}

func apeLatin1(data []byte) string {
	var text strings.Builder
	text.Grow(len(data))
	for _, b := range data {
		text.WriteRune(rune(b))
	}
	return text.String()
}

func validAPEKey(name []byte) bool {
	if len(name) < 2 || len(name) > 255 {
		return false
	}
	for _, b := range name {
		if b < 0x20 || b > 0x7e {
			return false
		}
	}
	return true
}

func apeTagKey(name string) tag.Key {
	switch strings.ToUpper(name) {
	case "TITLE":
		return tag.Title
	case "ARTIST":
		return tag.Artists
	case "ALBUM":
		return tag.Album
	case "ALBUM ARTIST", "ALBUMARTIST":
		return tag.AlbumArtists
	case "GENRE":
		return tag.Genres
	case "YEAR", "DATE":
		return tag.Date
	case "TRACK", "TRACKNUMBER":
		return tag.TrackNumber
	case "DISC", "DISCNUMBER":
		return tag.DiscNumber
	default:
		return tag.Unknown
	}
}
