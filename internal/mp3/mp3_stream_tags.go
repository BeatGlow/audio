package mp3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxID3Tag    = 16 << 20
	maxID3Text   = 1 << 20
	maxID3Frames = 4096
)

type id3FrameID string

const (
	id3Title          id3FrameID = "TIT2"
	id3Artist         id3FrameID = "TPE1"
	id3AlbumArtist    id3FrameID = "TPE2"
	id3Album          id3FrameID = "TALB"
	id3UserText       id3FrameID = "TXXX"
	id3PictureID      id3FrameID = "APIC"
	id3Genre          id3FrameID = "TCON"
	id3ReleaseDate    id3FrameID = "TDRL"
	id3RecordingDate  id3FrameID = "TDRC"
	id3Year           id3FrameID = "TYER"
	id3TrackNumber    id3FrameID = "TRCK"
	id3DiscNumber     id3FrameID = "TPOS"
	id3V22Genre       id3FrameID = "TCO"
	id3V22Year        id3FrameID = "TYE"
	id3V22TrackNumber id3FrameID = "TRK"
	id3V22DiscNumber  id3FrameID = "TPA"
	id3V22Title       id3FrameID = "TT2"
	id3V22Artist      id3FrameID = "TP1"
	id3V22AlbumArtist id3FrameID = "TP2"
	id3V22Album       id3FrameID = "TAL"
	id3V22UserText    id3FrameID = "TXX"
	id3V22Picture     id3FrameID = "PIC"
)

const (
	id3Namespace  = "id3"
	id3TextPrefix = 'T'
	id3PictureJPG = "JPG"
	id3PicturePNG = "PNG"
	mimeJPEG      = "image/jpeg"
	mimePNG       = "image/png"
)

// ReadTags parses leading ID3v2 metadata. Ordinary APIC frames retain a
// reference to the input so callers can load the encoded image on demand.
func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	var result tagdata.Result
	var header [ID3HeaderSize]byte
	if size < int64(len(ID3Signature)) {
		return result, nil
	}
	if _, err := source.ReadAt(header[:len(ID3Signature)], 0); err != nil {
		return result, err
	}
	if string(header[:len(ID3Signature)]) != ID3Signature {
		return result, nil
	}
	if _, err := source.ReadAt(header[len(ID3Signature):], int64(len(ID3Signature))); err != nil {
		return result, err
	}
	tagSize, valid := ID3v2Size(header[:])
	version := header[3]
	if !valid || version < 2 || version > 4 || tagSize > size || tagSize > maxID3Tag {
		return result, fmt.Errorf("invalid ID3 tag extent or version")
	}
	end := tagSize
	if version == 4 && header[5]&0x10 != 0 {
		end -= ID3HeaderSize
	}
	body := io.NewSectionReader(source, ID3HeaderSize, end-ID3HeaderSize)
	if version == 2 && header[5]&0x40 != 0 {
		return result, fmt.Errorf("compressed ID3v2.2 tags are unsupported")
	}
	frames := id3TagReader{source: body}
	if version < 4 && header[5]&0x80 != 0 {
		frames.unsync = &id3UnsyncReader{
			source:    body,
			remaining: -1,
		}
	}
	limit := body.Size()
	var offset int64
	if version >= 3 && header[5]&0x40 != 0 {
		var extended [4]byte
		if _, err := frames.readAt(extended[:], 0); err != nil {
			return result, err
		}
		offset = int64(binary.BigEndian.Uint32(extended[:])) + 4
		if version == 4 {
			var ok bool
			offset, ok = synchsafe(extended[:])
			if !ok || offset < 6 {
				return result, fmt.Errorf("invalid ID3 extended header")
			}
		}
		if offset > limit {
			return result, io.ErrUnexpectedEOF
		}
	}
	frameHeaderSize := 10
	if version == 2 {
		frameHeaderSize = 6
	}
	for count := 0; offset <= limit-int64(frameHeaderSize); count++ {
		if count == maxID3Frames {
			return result, fmt.Errorf("ID3 frame limit exceeded")
		}
		var frame [10]byte
		if n, err := frames.readAt(frame[:frameHeaderSize], offset); err != nil {
			if frames.unsync != nil && n == 0 && errors.Is(err, io.EOF) {
				break
			}
			return result, err
		}
		if frame[0] == 0 {
			break
		}
		name, length, supported, unsync, extra := id3Frame(frame, version, header[5]&0x80 != 0)
		offset += int64(frameHeaderSize)
		if length < 0 || length > limit-offset || extra > length {
			return result, fmt.Errorf("invalid ID3 frame extent")
		}
		if supported && extra < length {
			if name == id3PictureID || name == id3V22Picture {
				decodedSize := int64(-1)
				if version == 4 && unsync && frame[9]&1 != 0 {
					var indicator [4]byte
					if _, err := frames.readAt(indicator[:], offset+extra-4); err != nil {
						return result, err
					}
					if declared, ok := synchsafe(indicator[:]); ok {
						decodedSize = declared
					}
				}
				picture, err := frames.readPicture(offset+extra, length-extra, name, unsync, decodedSize)
				if err != nil {
					return result, err
				}
				if picture.MIMEType != "" {
					result.Pictures = append(result.Pictures, picture)
					if frames.unsync != nil {
						// In a whole-tag unsynchronized tag, later frame offsets
						// depend on bytes in this image. Stop at its first cover.
						return result, nil
					}
				}
			} else if err := readID3TextFrame(&result, &frames, offset+extra, length-extra, name, unsync); err != nil {
				return result, err
			}
		}
		offset += length
	}
	return result, nil
}

func id3Frame(header [10]byte, version byte, allUnsynchronized bool) (name id3FrameID, size int64, supported, unsync bool, extra int64) {
	if version == 2 {
		return id3FrameID(header[:3]), int64(binary.BigEndian.Uint32(header[2:6]) & 0xffffff), true, false, 0
	}
	name = id3FrameID(header[:4])
	if version == 3 {
		if header[9]&0x20 != 0 {
			extra++
		}
		return name, int64(binary.BigEndian.Uint32(header[4:8])), header[9]&0xc0 == 0, false, extra
	}
	size, ok := synchsafe(header[4:8])
	if !ok {
		size = -1
	}
	if header[9]&0x40 != 0 {
		extra++
	}
	if header[9]&0x01 != 0 {
		extra += 4
	}
	return name, size, header[9]&0x0c == 0, allUnsynchronized || header[9]&2 != 0, extra
}

func synchsafe(value []byte) (int64, bool) {
	var size int64
	for _, b := range value {
		if b&0x80 != 0 {
			return 0, false
		}
		size = size<<7 | int64(b)
	}
	return size, true
}

func readID3TextFrame(result *tagdata.Result, source *id3TagReader, at, size int64, name id3FrameID, unsync bool) error {
	if name[0] != id3TextPrefix {
		return nil
	}
	if size > maxID3Text {
		return fmt.Errorf("ID3 text frame exceeds metadata limit")
	}
	data := make([]byte, int(size))
	if _, err := source.readAt(data, at); err != nil {
		return err
	}
	if unsync {
		length, _ := unstuffID3(data, false)
		data = data[:length]
	}
	if len(data) == 0 || data[0] > 3 {
		return nil
	}
	encoding, body := data[0], data[1:]
	field := tagdata.SourceTag{
		Namespace: id3Namespace,
		Name:      string(name),
	}
	if name == id3UserText || name == id3V22UserText {
		description, rest, _ := cutID3Text(body, encoding)
		field.Qualifier, body = id3Text(description, encoding), rest
	}
	for {
		value, rest, found := cutID3Text(body, encoding)
		field.Values = append(field.Values, id3Text(value, encoding))
		if !found || len(rest) == 0 {
			break
		}
		body = rest
	}
	text := tagdata.Text{
		SourceTag: field,
		Key:       id3Key(name),
	}
	if text.Key == tag.Genres {
		text.Normalized = id3GenreNames(field.Values)
	}
	if name == id3UserText || name == id3V22UserText {
		switch strings.ToUpper(field.Qualifier) {
		case id3TrackTotal, "TOTALTRACKS":
			text.Key = tag.TrackCount
		case id3DiscTotal, "TOTALDISCS":
			text.Key = tag.DiscCount
		}
	}
	result.Texts = append(result.Texts, text)
	return nil
}

func id3GenreNames(values []string) []string {
	var names []string
	for _, value := range values {
		for strings.HasPrefix(value, "(") {
			if strings.HasPrefix(value, "((") {
				value = value[1:]
				break
			}
			code, rest, found := strings.Cut(value[1:], ")")
			name := id3GenreName(code)
			if !found || name == "" {
				break
			}
			names = append(names, name)
			value = rest
		}
		if value != "" {
			if name := id3GenreName(value); name != "" {
				value = name
			}
			names = append(names, value)
		}
	}
	return names
}

func id3GenreName(code string) string {
	switch code {
	case "RX":
		return "Remix"
	case "CR":
		return "Cover"
	}
	index, err := strconv.ParseUint(code, 10, 8)
	if err != nil {
		return ""
	}
	return tagdata.ID3GenreName(index)
}

func id3Key(name id3FrameID) tag.Key {
	switch name {
	case id3Genre, id3V22Genre:
		return tag.Genres
	case id3ReleaseDate, id3RecordingDate, id3Year, id3V22Year:
		return tag.Date
	case id3TrackNumber, id3V22TrackNumber:
		return tag.TrackNumber
	case id3DiscNumber, id3V22DiscNumber:
		return tag.DiscNumber
	case id3Title, id3V22Title:
		return tag.Title
	case id3Artist, id3V22Artist:
		return tag.Artists
	case id3AlbumArtist, id3V22AlbumArtist:
		return tag.AlbumArtists
	case id3Album, id3V22Album:
		return tag.Album
	default:
		return tag.Unknown
	}
}

func cutID3Text(data []byte, encoding byte) (value, rest []byte, found bool) {
	if encoding == 1 || encoding == 2 {
		for i := 0; i+1 < len(data); i += 2 {
			if data[i] == 0 && data[i+1] == 0 {
				return data[:i], data[i+2:], true
			}
		}
		return data, nil, false
	}
	return bytes.Cut(data, []byte{0})
}

func id3Text(data []byte, encoding byte) string {
	if encoding == 3 {
		return strings.ToValidUTF8(string(data), "�")
	}
	if encoding == 0 {
		runes := make([]rune, len(data))
		for i, b := range data {
			runes[i] = rune(b)
		}
		return string(runes)
	}
	order := binary.ByteOrder(binary.BigEndian)
	if encoding == 1 && len(data) >= 2 {
		switch binary.BigEndian.Uint16(data) {
		case 0xfffe:
			order = binary.LittleEndian
			data = data[2:]
		case 0xfeff:
			data = data[2:]
		}
	}
	words := make([]uint16, len(data)/2)
	for i := range words {
		words[i] = order.Uint16(data[i*2:])
	}
	return string(utf16.Decode(words))
}

// unstuffID3 removes inserted zeros in place and carries the trailing byte
// state across reads.
func unstuffID3(data []byte, afterFF bool) (int, bool) {
	out := 0
	for _, value := range data {
		drop := afterFF && value == 0
		afterFF = value == 0xff
		if !drop {
			data[out] = value
			out++
		}
	}
	return out, afterFF
}
