package tagdata

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/BeatGlow/audio/tag"
)

// MaxVorbisComments bounds the number of fields in a Vorbis comment block.
const MaxVorbisComments = 4096

// ReadVorbisComments reads the little-endian comment payload shared by Vorbis
// and FLAC. It preserves fields parsed before any malformed comment.
func ReadVorbisComments(block *io.SectionReader, result *Result) error {
	vendor, err := readCommentSize(block)
	if err != nil {
		return err
	}
	if int64(vendor) > block.Size()-8 {
		return io.ErrUnexpectedEOF
	}
	if _, err := block.Seek(int64(vendor), io.SeekCurrent); err != nil {
		return err
	}
	count, err := readCommentSize(block)
	if err != nil {
		return err
	}
	if count > MaxVorbisComments {
		return errors.New("too many Vorbis comments")
	}
	for range count {
		length, err := readCommentSize(block)
		if err != nil {
			return err
		}
		position, err := block.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		if int64(length) > block.Size()-position {
			return io.ErrUnexpectedEOF
		}
		field := make([]byte, length)
		if _, err := io.ReadFull(block, field); err != nil {
			return err
		}
		appendVorbisField(result, string(field))
	}
	return nil
}

// ReadVorbisCommentBytes parses a complete comment payload already in memory.
// It copies field text because a container can reuse the input buffer.
func ReadVorbisCommentBytes(data []byte, result *Result) error {
	if len(data) < 8 {
		return io.ErrUnexpectedEOF
	}
	vendor := binary.LittleEndian.Uint32(data)
	if uint64(vendor) > uint64(len(data)-8) {
		return io.ErrUnexpectedEOF
	}
	data = data[4+int(vendor):]
	count := binary.LittleEndian.Uint32(data)
	if count > MaxVorbisComments {
		return errors.New("too many Vorbis comments")
	}
	data = data[4:]
	for range count {
		if len(data) < 4 {
			return io.ErrUnexpectedEOF
		}
		length := binary.LittleEndian.Uint32(data)
		data = data[4:]
		if uint64(length) > uint64(len(data)) {
			return io.ErrUnexpectedEOF
		}
		appendVorbisField(result, string(data[:length]))
		data = data[length:]
	}
	return nil
}

func appendVorbisField(result *Result, field string) {
	name, value, ok := strings.Cut(field, "=")
	if !ok || name == "" {
		return
	}
	result.Texts = append(result.Texts, Text{
		SourceTag: SourceTag{Namespace: "vorbis", Name: name, Values: []string{value}},
		Key:       vorbisKey(name),
	})
}

func readCommentSize(r io.Reader) (uint32, error) {
	var value [4]byte
	_, err := io.ReadFull(r, value[:])
	return binary.LittleEndian.Uint32(value[:]), err
}

func vorbisKey(name string) tag.Key {
	switch strings.ToUpper(name) {
	case "TITLE":
		return tag.Title
	case "ARTIST":
		return tag.Artists
	case "ALBUM":
		return tag.Album
	case "ALBUMARTIST":
		return tag.AlbumArtists
	case "GENRE":
		return tag.Genres
	case "DATE":
		return tag.Date
	case "TRACKNUMBER":
		return tag.TrackNumber
	case "TRACKTOTAL", "TOTALTRACKS":
		return tag.TrackCount
	case "DISCNUMBER":
		return tag.DiscNumber
	case "DISCTOTAL", "TOTALDISCS":
		return tag.DiscCount
	default:
		return tag.Unknown
	}
}
