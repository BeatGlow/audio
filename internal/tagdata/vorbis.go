package tagdata

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/BeatGlow/audio/tag"
)

const maxComments = 4096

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
	if count > maxComments {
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
		name, value, found := strings.Cut(string(field), "=")
		if !found || name == "" {
			continue
		}
		result.Texts = append(result.Texts, Text{
			SourceTag: SourceTag{
				Namespace: "vorbis",
				Name:      name,
				Values:    []string{value},
			},
			Key: vorbisKey(name),
		})
	}
	return nil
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
