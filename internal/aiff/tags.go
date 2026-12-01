// Package aiff reads metadata from AIFF and AIFF-C containers.
package aiff

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"

	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

const (
	namespace = "aiff"
	form      = "FORM"
	aiffForm  = "AIFF"
	aifcForm  = "AIFC"
	title     = "NAME"
	author    = "AUTH"
	copyright = "(c) "
	note      = "ANNO"
	comments  = "COMT"
	id3       = "ID3 "
	id3Lower  = "id3 "
)

// ReadTags scans AIFF text and ID3 chunks without reading sound data.
func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	var result tagdata.Result
	var header [iffchunks.FileHeaderSize]byte
	if _, err := source.ReadAt(header[:], 0); err != nil {
		return result, err
	}
	formType := string(header[8:])
	if string(header[:4]) != form || (formType != aiffForm && formType != aifcForm) {
		return result, fmt.Errorf("invalid AIFF form")
	}
	end := min(size, 8+int64(binary.BigEndian.Uint32(header[4:8])))
	budget := int64(iffchunks.MaxTagBytes)
	pos := int64(iffchunks.FileHeaderSize)
	for count := 0; pos < end; count++ {
		if count == iffchunks.MaxChunks {
			return result, fmt.Errorf("AIFF metadata chunk limit exceeded")
		}
		id, length, err := iffchunks.ReadHeader(source, pos, end, binary.BigEndian)
		if err != nil {
			return result, err
		}
		start := pos + iffchunks.HeaderSize
		pos, err = iffchunks.End(start, length, end)
		if err != nil {
			return result, err
		}
		switch id {
		case title, author, copyright, note, comments, id3, id3Lower:
			if err := iffchunks.Reserve(&budget, length); err != nil {
				return result, err
			}
			if err := readTagChunk(&result, io.NewSectionReader(source, start, length), id); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}

func readTagChunk(result *tagdata.Result, block *io.SectionReader, id string) error {
	switch id {
	case id3, id3Lower:
		tags, err := wire.ReadTags(block, block.Size())
		if len(result.Texts)+len(result.Pictures)+len(tags.Texts)+len(tags.Pictures) > iffchunks.MaxChunks {
			return fmt.Errorf("AIFF metadata field limit exceeded")
		}
		result.Texts = append(result.Texts, tags.Texts...)
		result.Pictures = append(result.Pictures, tags.Pictures...)
		return err
	case comments:
		return readComments(result, block)
	}
	if block.Size() > iffchunks.MaxTextBytes {
		return io.ErrShortBuffer
	}
	if len(result.Texts)+len(result.Pictures) == iffchunks.MaxChunks {
		return fmt.Errorf("AIFF metadata field limit exceeded")
	}
	raw, err := io.ReadAll(block)
	if err != nil {
		return err
	}
	key := tag.Unknown
	if id == title {
		key = tag.Title
	}
	addText(result, id, key, raw)
	return nil
}

func readComments(result *tagdata.Result, block *io.SectionReader) error {
	var count [2]byte
	if _, err := io.ReadFull(block, count[:]); err != nil {
		return err
	}
	if int(binary.BigEndian.Uint16(count[:]))+len(result.Texts)+len(result.Pictures) > iffchunks.MaxChunks {
		return fmt.Errorf("AIFF comment limit exceeded")
	}
	var header [8]byte
	for range binary.BigEndian.Uint16(count[:]) {
		if _, err := io.ReadFull(block, header[:]); err != nil {
			return err
		}
		size := int(binary.BigEndian.Uint16(header[6:8]))
		padded := make([]byte, size+size%2)
		if _, err := io.ReadFull(block, padded); err != nil {
			return err
		}
		addText(result, comments, tag.Unknown, padded[:size])
	}
	return nil
}

func addText(result *tagdata.Result, id string, key tag.Key, raw []byte) {
	value := strings.ToValidUTF8(string(raw), "\uFFFD")
	result.Texts = append(result.Texts, tagdata.Text{
		Key: key,
		SourceTag: tagdata.SourceTag{
			Namespace: namespace,
			Name:      id,
			Values:    []string{value},
		},
	})
}
