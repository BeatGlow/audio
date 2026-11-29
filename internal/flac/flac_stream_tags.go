package flac

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxCommentBytes   = 1 << 20
	maxPictureText    = 64 << 10
	maxMetadataBlocks = 4096
	maxStreamPicture  = 4 << 20
	maxStreamTagBytes = 8 << 20
	vorbisCommentType = 4
	pictureBlockType  = 6
)

type vorbisField string

const (
	vorbisTitle       vorbisField = "TITLE"
	vorbisArtist      vorbisField = "ARTIST"
	vorbisAlbum       vorbisField = "ALBUM"
	vorbisAlbumArtist vorbisField = "ALBUMARTIST"
	vorbisGenre       vorbisField = "GENRE"
	vorbisDate        vorbisField = "DATE"
	vorbisTrackNumber vorbisField = "TRACKNUMBER"
	vorbisDiscNumber  vorbisField = "DISCNUMBER"
)

const vorbisNamespace = "vorbis"

// ReadTags reads the leading FLAC metadata blocks through a bounded view.
// The returned pictures refer to the encoded bytes in source.
func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	var result tagdata.Result
	var header [4]byte
	for offset, count := int64(4), 0; count < maxMetadataBlocks; count++ {
		if offset > size-4 {
			return result, io.ErrUnexpectedEOF
		}
		if _, err := source.ReadAt(header[:], offset); err != nil {
			return result, err
		}
		length := int64(binary.BigEndian.Uint32(header[:]) & 0xffffff)
		offset += 4
		if length > size-offset || offset+length > metadataLimit {
			return result, fmt.Errorf("FLAC metadata extent exceeds input or metadata limit")
		}
		if err := readTagBlock(&result, source, offset, length, header[0]&0x7f); err != nil {
			return result, err
		}
		offset += length
		if header[0]&0x80 != 0 {
			return result, nil
		}
	}
	return result, fmt.Errorf("FLAC metadata block limit exceeded")
}

func streamTagLimit(kind byte) int {
	switch kind {
	case vorbisCommentType:
		return maxCommentBytes
	case pictureBlockType:
		return maxStreamPicture
	default:
		return -1
	}
}

func readTagBlock(result *tagdata.Result, source io.ReaderAt, offset, length int64, kind byte) error {
	block := io.NewSectionReader(source, offset, length)
	switch kind {
	case vorbisCommentType:
		if length > maxCommentBytes {
			return fmt.Errorf("FLAC comments exceed metadata limit")
		}
		return readComments(block, result)
	case pictureBlockType:
		picture, ok, err := readPicture(block, source, offset)
		if err != nil {
			return err
		}
		if ok {
			result.Pictures = append(result.Pictures, picture)
		}
	}
	return nil
}

func readComments(block *io.SectionReader, result *tagdata.Result) error {
	vendor, err := readUint32(block, binary.LittleEndian)
	if err != nil {
		return err
	}
	if int64(vendor) > block.Size()-8 {
		return io.ErrUnexpectedEOF
	}
	if _, err := block.Seek(int64(vendor), io.SeekCurrent); err != nil {
		return err
	}
	count, err := readUint32(block, binary.LittleEndian)
	if err != nil {
		return err
	}
	if count > maxMetadataBlocks {
		return fmt.Errorf("FLAC comment count exceeds metadata limit")
	}
	for range count {
		value, err := readTagString(block, binary.LittleEndian, maxCommentBytes)
		if err != nil {
			return err
		}
		name, value, found := strings.Cut(value, "=")
		if !found || name == "" {
			continue
		}
		result.Texts = append(result.Texts, tagdata.Text{
			SourceTag: tagdata.SourceTag{
				Namespace: vorbisNamespace,
				Name:      name,
				Values:    []string{value},
			},
			Key: vorbisKey(name),
		})
	}
	return nil
}

func vorbisKey(name string) tag.Key {
	switch vorbisField(strings.ToUpper(name)) {
	case vorbisGenre:
		return tag.Genres
	case vorbisDate:
		return tag.Date
	case vorbisTrackNumber:
		return tag.TrackNumber
	case vorbisDiscNumber:
		return tag.DiscNumber
	case vorbisTitle:
		return tag.Title
	case vorbisArtist:
		return tag.Artists
	case vorbisAlbum:
		return tag.Album
	case vorbisAlbumArtist:
		return tag.AlbumArtists
	default:
		return tag.Unknown
	}
}

func readPicture(block *io.SectionReader, source io.ReaderAt, offset int64) (tagdata.Artwork, bool, error) {
	pictureType, err := readUint32(block, binary.BigEndian)
	if err != nil {
		return tagdata.Artwork{}, false, err
	}
	mime, err := readTagString(block, binary.BigEndian, maxPictureText)
	if err != nil {
		return tagdata.Artwork{}, false, err
	}
	description, err := readTagString(block, binary.BigEndian, maxPictureText)
	if err != nil {
		return tagdata.Artwork{}, false, err
	}
	if _, err := block.Seek(16, io.SeekCurrent); err != nil {
		return tagdata.Artwork{}, false, err
	}
	size, err := readUint32(block, binary.BigEndian)
	if err != nil {
		return tagdata.Artwork{}, false, err
	}
	position, err := block.Seek(0, io.SeekCurrent)
	if err != nil {
		return tagdata.Artwork{}, false, err
	}
	if size == 0 || int64(size) > block.Size()-position {
		return tagdata.Artwork{}, false, io.ErrUnexpectedEOF
	}
	if !strings.HasPrefix(mime, "image/") {
		return tagdata.Artwork{}, false, nil
	}
	role := tagdata.Other
	switch pictureType {
	case 3:
		role = tagdata.FrontCover
	case 4:
		role = tagdata.BackCover
	}
	return tagdata.NewArtwork(source, offset+position, int64(size), mime, role, description), true, nil
}

func readTagString(block *io.SectionReader, order binary.ByteOrder, limit uint32) (string, error) {
	length, err := readUint32(block, order)
	if err != nil {
		return "", err
	}
	position, err := block.Seek(0, io.SeekCurrent)
	if err != nil {
		return "", err
	}
	if length > limit || int64(length) > block.Size()-position {
		return "", fmt.Errorf("invalid FLAC metadata string length")
	}
	value := make([]byte, int(length))
	if _, err := io.ReadFull(block, value); err != nil {
		return "", err
	}
	return string(value), nil
}

func readUint32(r io.Reader, order binary.ByteOrder) (uint32, error) {
	var value [4]byte
	_, err := io.ReadFull(r, value[:])
	return order.Uint32(value[:]), err
}
