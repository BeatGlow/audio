package codec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

func readAPETags(file io.ReaderAt, size int64) (tagdata.Result, error) {
	const (
		footerBytes = 32
		id3v1Bytes  = 128
		maxTagBytes = 16 << 20
	)
	var result tagdata.Result
	var footer [footerBytes]byte
	if size < footerBytes {
		return result, nil
	}
	end := size
	if err := apeReadAt(file, footer[:], end-footerBytes); err != nil {
		return result, err
	}
	if string(footer[:8]) != "APETAGEX" && size >= id3v1Bytes+footerBytes {
		var signature [3]byte
		if err := apeReadAt(file, signature[:], end-id3v1Bytes); err != nil {
			return result, err
		}
		if string(signature[:]) == "TAG" {
			end -= id3v1Bytes
			if err := apeReadAt(file, footer[:], end-footerBytes); err != nil {
				return result, err
			}
		}
	}
	if string(footer[:8]) != "APETAGEX" || binary.LittleEndian.Uint32(footer[8:]) != 2000 {
		return result, nil
	}

	le := binary.LittleEndian
	tagBytes := int64(le.Uint32(footer[12:]))
	items := le.Uint32(footer[16:])
	flags := le.Uint32(footer[20:])
	// The vendor encoder can set the footer-absent bit on a present footer.
	if tagBytes < footerBytes || tagBytes > min(end, maxTagBytes) ||
		items > 4096 || flags&(1<<29) != 0 {
		return result, errors.New("invalid APEv2 footer")
	}
	if items == 0 {
		return result, nil
	}
	data := make([]byte, tagBytes-footerBytes)
	if err := apeReadAt(file, data, end-tagBytes); err != nil {
		return result, err
	}

	for range items {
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
			return result, errors.New("invalid APEv2 tag key")
		}
		value := rest[:length]
		data = rest[length:]
		if itemFlags&6 != 0 || !utf8.Valid(value) || len(value) > 1<<20 {
			continue
		}
		var values []string
		for part := range strings.SplitSeq(string(value), "\x00") {
			if part != "" {
				values = append(values, part)
			}
		}
		if len(values) != 0 {
			key := string(name)
			result.Texts = append(result.Texts, tagdata.Text{
				SourceTag: tagdata.SourceTag{Namespace: "apev2", Name: key, Values: values},
				Key:       apeTagKey(key),
			})
		}
	}
	return result, nil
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
