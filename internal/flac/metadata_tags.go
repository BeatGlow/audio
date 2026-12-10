package flac

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxCommentBytes   = 1 << 20
	maxPictureText    = 64 << 10
	maxMetadataBlocks = 4096
)

var errMetadataLimit = errors.New("FLAC metadata limit exceeded")

// ReadTags reads the leading native FLAC metadata. Pictures retain a bounded
// reference to their encoded bytes in source. Other blocks are not read, and
// comments and pictures past [MetadataByteLimit] are left out.
func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	var result tagdata.Result
	if size < int64(streamHeaderSize) {
		return result, io.ErrUnexpectedEOF
	}
	var raw [streamHeaderSize]byte
	if err := readMetadataAt(source, raw[:], 0); err != nil {
		return result, err
	}
	info, err := ParseStreamHeader(raw[:])
	if err != nil {
		return result, err
	}
	nextHeader := raw[:metadataHeaderSize]
	offset := int64(streamHeaderSize)
	remaining := MetadataByteLimit
	for count, last := 1, info.LastMetadata; !last; count++ {
		if count == maxMetadataBlocks {
			return result, errMetadataLimit
		}
		if offset > size-metadataHeaderSize {
			return result, io.ErrUnexpectedEOF
		}
		if err := readMetadataAt(source, nextHeader, offset); err != nil {
			return result, err
		}
		block, err := parseMetadataHeader(nextHeader)
		if err != nil {
			return result, err
		}
		offset += metadataHeaderSize
		if int64(block.size) > size-offset {
			return result, io.ErrUnexpectedEOF
		}
		if err := readMetadataBody(source, offset, block, &remaining, &result); err != nil {
			return result, err
		}
		offset += int64(block.size)
		last = block.last
	}
	return result, nil
}

func readMetadataAt(source io.ReaderAt, data []byte, offset int64) error {
	n, err := source.ReadAt(data, offset)
	if n == len(data) && (err == nil || errors.Is(err, io.EOF)) {
		return nil
	}
	if err == nil {
		return io.ErrUnexpectedEOF
	}
	return metadataEOF(err)
}

func metadataEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// readMetadataBody reads one block and takes the bytes it keeps in memory
// from remaining.
func readMetadataBody(source io.ReaderAt, offset int64, block metadataHeader, remaining *int, result *tagdata.Result) error {
	switch block.kind {
	case streamInfoBlock:
		return errors.New("duplicate FLAC STREAMINFO block")
	case vorbisCommentBlock:
		if block.size > min(maxCommentBytes, *remaining) {
			return nil
		}
		*remaining -= block.size
		data := make([]byte, block.size)
		if err := readMetadataAt(source, data, offset); err != nil {
			return err
		}
		return tagdata.ReadVorbisCommentBytes(data, result)
	case pictureBlock:
		count := len(result.Pictures)
		if err := readPicture(source, offset, int64(block.size), nil, result); err != nil {
			return err
		}
		if len(result.Pictures) == count {
			return nil
		}
		// Only the MIME type and description stay in memory.
		picture := result.Pictures[count]
		if text := len(picture.MIMEType) + len(picture.Description); text <= *remaining {
			*remaining -= text
		} else {
			result.Pictures = result.Pictures[:count]
		}
	}
	return nil
}

// ReadPacketTags reads a complete non-STREAMINFO metadata block from an Ogg
// packet. Packet storage can be reused once this call returns.
func ReadPacketTags(packet []byte, result *tagdata.Result) error {
	block, err := parseMetadataHeader(packet)
	if err != nil {
		return err
	}
	if block.size != len(packet)-metadataHeaderSize {
		return io.ErrUnexpectedEOF
	}
	return readMemoryTags(packet[metadataHeaderSize:], block.kind, true, result)
}

func readMemoryTags(body []byte, kind byte, borrowed bool, result *tagdata.Result) error {
	switch kind {
	case streamInfoBlock:
		return errors.New("duplicate FLAC STREAMINFO block")
	case vorbisCommentBlock:
		if len(body) > maxCommentBytes {
			return errMetadataLimit
		}
		return tagdata.ReadVorbisCommentBytes(body, result)
	case pictureBlock:
		source := bytes.NewReader(body)
		var packet []byte
		if borrowed {
			packet = body
		}
		return readPicture(source, 0, int64(len(body)), packet, result)
	}
	return nil
}

// readPicture reads the FLAC picture fields in order. Dimensions describe the
// image but do not determine the encoded extent.
func readPicture(source io.ReaderAt, offset, length int64, packet []byte, result *tagdata.Result) error {
	r := io.NewSectionReader(source, offset, length)
	var pictureType [4]byte
	if _, err := io.ReadFull(r, pictureType[:]); err != nil {
		return metadataEOF(err)
	}
	mime, err := readPictureText(r)
	if err != nil {
		return err
	}
	desc, err := readPictureText(r)
	if err != nil {
		return err
	}
	var fields [20]byte
	if _, err := io.ReadFull(r, fields[:]); err != nil {
		return metadataEOF(err)
	}
	extent := int64(binary.BigEndian.Uint32(fields[16:]))
	start, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if extent == 0 || extent > length-start {
		return io.ErrUnexpectedEOF
	}
	if !strings.HasPrefix(mime, "image/") {
		return nil
	}
	role := tag.ArtworkOther
	switch binary.BigEndian.Uint32(pictureType[:]) {
	case 3:
		role = tag.ArtworkFront
	case 4:
		role = tag.ArtworkBack
	}
	if packet != nil {
		// Ogg pages and continued packet buffers are reused after each packet.
		source = bytes.NewReader(bytes.Clone(packet[start : start+extent]))
		offset, start = 0, 0
	}
	result.Pictures = append(result.Pictures, tagdata.NewArtwork(source, offset+start, extent, mime, role, desc))
	return nil
}

func readPictureText(r *io.SectionReader) (string, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return "", metadataEOF(err)
	}
	length := int64(binary.BigEndian.Uint32(size[:]))
	if length > maxPictureText {
		return "", errMetadataLimit
	}
	start, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return "", err
	}
	if length > r.Size()-start {
		return "", io.ErrUnexpectedEOF
	}
	buf := make([]byte, int(length))
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", metadataEOF(err)
	}
	return string(buf), nil
}

// ReadStreamTags walks metadata after STREAMINFO and leaves r at the first audio
// frame. It buffers comment blocks, and picture blocks when pictures is set, up
// to [MetadataByteLimit] in total. It discards every other block.
func ReadStreamTags(r *bufio.Reader, last, pictures bool, tags *tagdata.Result) error {
	remaining := MetadataByteLimit
	var raw [metadataHeaderSize]byte
	for count := 1; !last; count++ {
		if count == maxMetadataBlocks {
			return errMetadataLimit
		}
		if _, err := io.ReadFull(r, raw[:]); err != nil {
			return metadataEOF(err)
		}
		block, err := parseMetadataHeader(raw[:])
		if err != nil {
			return err
		}
		if block.kind == streamInfoBlock {
			return errors.New("duplicate FLAC STREAMINFO block")
		}
		last = block.last
		keep := block.kind == vorbisCommentBlock && block.size <= maxCommentBytes ||
			block.kind == pictureBlock && pictures
		if !keep || block.size > remaining {
			if _, err := r.Discard(block.size); err != nil {
				return metadataEOF(err)
			}
			continue
		}
		remaining -= block.size
		body := make([]byte, block.size)
		if _, err := io.ReadFull(r, body); err != nil {
			return metadataEOF(err)
		}
		// Metadata content errors do not prevent sequential audio decoding.
		_ = readMemoryTags(body, block.kind, false, tags)
	}
	return nil
}
