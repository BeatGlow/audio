package codec

import (
	"bytes"
	"errors"
	"io"
	"math/bits"
)

const (
	matroskaEBML    = 0x1a45dfa3
	matroskaSegment = 0x18538067
	matroskaCluster = 0x1f43b675
	matroskaTracks  = 0x1654ae6b
	matroskaTrack   = 0xae
	matroskaCodecID = 0x86

	maxMatroskaHeader   = 4 << 20
	maxMatroskaElements = 8192
)

type matroskaElement struct {
	id        uint64
	body, end int64
	unknown   bool
}

// Read only element headers while looking for the first cluster. Freeze that
// prefix and validate the track list so codec selection uses the same data.
func inspectMatroskaHeader(stream *io.SectionReader) ([]byte, error) {
	end, _, err := findMatroskaTracks(stream, stream.Size())
	if err != nil {
		return nil, err
	}
	prefix := make([]byte, end)
	if _, err := stream.ReadAt(prefix, 0); err != nil {
		return nil, err
	}
	end, tables, err := findMatroskaTracks(bytes.NewReader(prefix), stream.Size())
	if err != nil || end != int64(len(prefix)) {
		return nil, ErrUnsupportedFormat
	}
	budget := maxMatroskaElements
	source := bytes.NewReader(prefix)
	for _, tracks := range tables {
		if err := validateMatroskaTrackTable(source, tracks, &budget); err != nil {
			return nil, err
		}
	}
	return prefix, nil
}

func validateMatroskaTrackTable(source *bytes.Reader, table matroskaElement, budget *int) error {
	hasEntry := false
	for offset := table.body; offset < table.end; {
		entry, err := readMatroskaTrackElement(source, offset, table.end, budget)
		if err != nil {
			return err
		}
		offset = entry.end
		if entry.id != matroskaTrack {
			continue
		}
		hasEntry = true
		for field := entry.body; field < entry.end; {
			part, err := readMatroskaTrackElement(source, field, entry.end, budget)
			if err != nil {
				return err
			}
			field = part.end
			// WaxFlow's Vorbis codebooks can expand a short setup into
			// large tables and uninterruptible decode work.
			const vorbis = "A_VORBIS"
			if part.id == matroskaCodecID && part.end-part.body == int64(len(vorbis)) {
				var name [len(vorbis)]byte
				if _, err := source.ReadAt(name[:], part.body); err != nil {
					return err
				}
				if string(name[:]) == vorbis {
					return ErrUnsupportedFormat
				}
			}
		}
	}
	if !hasEntry {
		// Require an in-prefix track table so the demuxer cannot fall
		// back to an unvalidated table pointed to by a SeekHead.
		return ErrUnsupportedFormat
	}
	return nil
}

func readMatroskaTrackElement(source io.ReaderAt, offset, end int64, budget *int) (matroskaElement, error) {
	if *budget <= 0 {
		return matroskaElement{}, errPacketLimit
	}
	(*budget)--
	element, err := readMatroskaElement(source, offset, end)
	if err != nil {
		return matroskaElement{}, err
	}
	if element.unknown {
		return matroskaElement{}, ErrUnsupportedFormat
	}
	return element, nil
}

func findMatroskaTracks(source io.ReaderAt, size int64) (int64, []matroskaElement, error) {
	header, err := readMatroskaElement(source, 0, size)
	if err != nil || header.id != matroskaEBML || header.unknown {
		return 0, nil, ErrUnsupportedFormat
	}
	segment, err := readMatroskaElement(source, header.end, size)
	if err != nil || segment.id != matroskaSegment {
		return 0, nil, ErrUnsupportedFormat
	}
	var tables []matroskaElement
	offset := segment.body
	for range maxMatroskaElements {
		if offset >= maxMatroskaHeader {
			break
		}
		element, err := readMatroskaElement(source, offset, segment.end)
		if err != nil {
			return 0, nil, err
		}
		if element.id == matroskaCluster && len(tables) != 0 && element.body <= maxMatroskaHeader {
			return element.body, tables, nil
		}
		if element.id == matroskaCluster || element.unknown {
			return 0, nil, ErrUnsupportedFormat
		}
		if element.id == matroskaTracks {
			tables = append(tables, element)
		}
		offset = element.end
	}
	return 0, nil, errors.New("matroska header exceeds the decode limit")
}

func readMatroskaElement(source io.ReaderAt, offset, limit int64) (matroskaElement, error) {
	if offset < 0 || limit-offset < 2 {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	var header [12]byte
	n, err := source.ReadAt(header[:min(int64(len(header)), limit-offset)], offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return matroskaElement{}, err
	}
	data := header[:n]
	id, idWidth := matroskaVINT(data, false)
	if idWidth == 0 || idWidth > 4 {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	length, sizeWidth := matroskaVINT(data[idWidth:], true)
	if sizeWidth == 0 {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	body := offset + int64(idWidth+sizeWidth)
	unknown := length == uint64(1)<<(7*sizeWidth)-1
	if unknown {
		return matroskaElement{id: id, body: body, end: limit, unknown: true}, nil
	}
	if length > uint64(limit-body) {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	return matroskaElement{id: id, body: body, end: body + int64(length)}, nil
}

func matroskaVINT(data []byte, size bool) (uint64, int) {
	if len(data) == 0 || data[0] == 0 {
		return 0, 0
	}
	width := bits.LeadingZeros8(data[0]) + 1
	if width > len(data) {
		return 0, 0
	}
	value := uint64(data[0])
	if size {
		value &= uint64(0xff >> width)
	}
	for _, next := range data[1:width] {
		value = value<<8 | uint64(next)
	}
	return value, width
}
