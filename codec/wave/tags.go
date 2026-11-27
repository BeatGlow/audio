package wave

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	riffTagNamespace = "riff-info"
	riffTitle        = "INAM"
	riffArtist       = "IART"
	riffProduct      = "IPRD"
	riffGenre        = "IGNR"
	riffDate         = "ICRD"
	riffTrack        = "ITRK"
	riffList         = "LIST"
	riffInfo         = "INFO"
	riffData         = "data"
	riffDS64         = "ds64"
	riffID3          = "ID3 "
	riffID3Lower     = "id3 "
	riffSize64       = math.MaxUint32
)

// ReadTags scans RIFF INFO and ID3 chunks, including tags after the audio.
// PCM data is skipped using the container's chunk extents.
func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	var result tagdata.Result
	var header [fileHeader]byte
	if _, err := source.ReadAt(header[:], 0); err != nil {
		return result, err
	}
	if !Sniff(header[:]) {
		return result, ErrUnsupported
	}
	end := size
	if string(header[:4]) == riffSignature {
		length := binary.LittleEndian.Uint32(header[4:8])
		if length != 0 && length != riffSize64 {
			end = min(size, 8+int64(length))
		}
	}
	budget := int64(iffchunks.MaxTagBytes)
	sizes := riffExtendedSizes{data: unknownDataSize}
	pos := int64(fileHeader)
	for count := 0; pos < end; count++ {
		if count == iffchunks.MaxChunks {
			return result, ErrMetadataLimit
		}
		id, length, err := iffchunks.ReadHeader(source, pos, end, binary.LittleEndian)
		if err != nil {
			return result, err
		}
		start := pos + chunkHeader
		if length == riffSize64 {
			length, err = sizes.resolve(id)
			if err != nil {
				return result, err
			}
			if length == unknownDataSize {
				return result, nil // Streaming data consumes the remaining input.
			}
		}
		pos, err = iffchunks.End(start, length, end)
		if err != nil {
			return result, err
		}
		block := io.NewSectionReader(source, start, length)
		switch id {
		case riffDS64:
			if err := sizes.read(block); err != nil {
				return result, err
			}
			end = min(end, sizes.end)
			if end < pos {
				return result, ErrInvalidHeader
			}
		case riffList, riffID3, riffID3Lower:
			if err := readTagChunk(&result, block, id, &budget); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}

func readStreamTags(r io.Reader, result *tagdata.Result, id string, size int64) error {
	raw := make([]byte, int(size))
	if _, err := io.ReadFull(r, raw); err != nil {
		return err
	}
	// Optional payload failures leave PCM playback intact once the chunk
	// itself has been consumed successfully.
	_ = readTagChunk(result, io.NewSectionReader(bytes.NewReader(raw), 0, size), id, &size)
	return nil
}

func readTagChunk(result *tagdata.Result, block *io.SectionReader, id string, budget *int64) error {
	if id != riffList {
		if err := iffchunks.Reserve(budget, block.Size()); err != nil {
			return ErrMetadataLimit
		}
		tags, err := mp3.ReadTags(block, block.Size())
		if len(result.Texts)+len(result.Pictures)+len(tags.Texts)+len(tags.Pictures) > iffchunks.MaxChunks {
			return ErrMetadataLimit
		}
		result.Texts = append(result.Texts, tags.Texts...)
		result.Pictures = append(result.Pictures, tags.Pictures...)
		return err
	}
	var form [4]byte
	if _, err := block.ReadAt(form[:], 0); err != nil {
		return err
	}
	if string(form[:]) != riffInfo {
		return nil
	}
	pos := int64(len(form))
	for count := 0; pos < block.Size(); count++ {
		if count == iffchunks.MaxChunks || len(result.Texts)+len(result.Pictures) == iffchunks.MaxChunks {
			return ErrMetadataLimit
		}
		field, size, err := iffchunks.ReadHeader(block, pos, block.Size(), binary.LittleEndian)
		if err != nil {
			return err
		}
		start := pos + chunkHeader
		pos, err = iffchunks.End(start, size, block.Size())
		if err != nil {
			return err
		}
		if size > iffchunks.MaxTextBytes || iffchunks.Reserve(budget, chunkHeader+size) != nil {
			return ErrMetadataLimit
		}
		data := make([]byte, int(size))
		if _, err := block.ReadAt(data, start); err != nil && size != 0 {
			return err
		}
		value := strings.ToValidUTF8(string(bytes.TrimRight(data, "\x00")), "\uFFFD")
		result.Texts = append(result.Texts, tagdata.Text{
			Key:       riffKey(field),
			SourceTag: tagdata.SourceTag{Namespace: riffTagNamespace, Name: field, Values: []string{value}},
		})
	}
	return nil
}

func riffKey(name string) tag.Key {
	switch name {
	case riffGenre:
		return tag.Genres
	case riffDate:
		return tag.Date
	case riffTrack:
		return tag.TrackNumber
	case riffTitle:
		return tag.Title
	case riffArtist:
		return tag.Artists
	case riffProduct:
		return tag.Album
	default:
		return tag.Unknown
	}
}

type riffExtendedSizes struct {
	end, data int64
	other     map[string][]int64
}

func (s *riffExtendedSizes) read(source *io.SectionReader) error {
	var header [ds64Size]byte
	if s.end != 0 {
		return ErrInvalidHeader
	}
	if _, err := io.ReadFull(source, header[:]); err != nil {
		return err
	}
	riffSize := binary.LittleEndian.Uint64(header[:8])
	dataSize := binary.LittleEndian.Uint64(header[8:16])
	count := binary.LittleEndian.Uint32(header[24:28])
	if riffSize > math.MaxInt64-8 || dataSize > maxDataSize ||
		count > iffchunks.MaxChunks || int64(count)*12 > source.Size()-ds64Size {
		return ErrInvalidHeader
	}
	s.end, s.data = 8+int64(riffSize), int64(dataSize)
	if count != 0 {
		s.other = make(map[string][]int64)
	}
	var entry [12]byte
	for range count {
		if _, err := io.ReadFull(source, entry[:]); err != nil {
			return err
		}
		length := binary.LittleEndian.Uint64(entry[4:])
		if length > math.MaxInt64 {
			return ErrInvalidHeader
		}
		id := string(entry[:4])
		s.other[id] = append(s.other[id], int64(length))
	}
	return nil
}

func (s *riffExtendedSizes) resolve(id string) (int64, error) {
	if id == riffData {
		return s.data, nil
	}
	sizes := s.other[id]
	if len(sizes) == 0 {
		return 0, fmt.Errorf("%w: missing size for %q", ErrInvalidHeader, id)
	}
	s.other[id] = sizes[1:]
	return sizes[0], nil
}
