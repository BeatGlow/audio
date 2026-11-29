package codec

import (
	"context"
	"errors"
	"io"
	"math/bits"
	"os"

	"github.com/BeatGlow/audio"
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
		return matroskaElement{}, audio.ErrUnsupportedFormat
	}
	return element, nil
}

func findMatroskaTracks(source io.ReaderAt, size int64) (int64, []matroskaElement, error) {
	header, err := readMatroskaElement(source, 0, size)
	if err != nil || header.id != matroskaEBML || header.unknown {
		return 0, nil, audio.ErrUnsupportedFormat
	}
	segment, err := readMatroskaElement(source, header.end, size)
	if err != nil || segment.id != matroskaSegment {
		return 0, nil, audio.ErrUnsupportedFormat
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
			return 0, nil, audio.ErrUnsupportedFormat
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
	return parseMatroskaElement(header[:n], offset, limit)
}

func parseMatroskaElement(data []byte, offset, limit int64) (matroskaElement, error) {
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
		return matroskaElement{
			id:      id,
			body:    body,
			end:     limit,
			unknown: true,
		}, nil
	}
	if length > uint64(limit-body) {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	return matroskaElement{
		id:   id,
		body: body,
		end:  body + int64(length),
	}, nil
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

const (
	maxMatroskaRead       = 16 << 20
	maxMatroskaPacket     = 1 << 20
	minMatroskaReadWindow = 256
	maxMatroskaReadWindow = 16 << 10
)

// Local regular files can serve adjacent EBML headers and audio payloads
// from one read. Keep custom ReaderAt sources on their exact-read path.
func matroskaFileReadWindow(ctx context.Context, input *io.SectionReader, source io.ReaderAt) *io.SectionReader {
	for {
		section, ok := source.(*io.SectionReader)
		if !ok {
			break
		}
		source, _, _ = section.Outer()
	}
	file, ok := source.(*os.File)
	if !ok {
		return input
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return input
	}
	window := &matroskaReadWindow{source: input}
	return io.NewSectionReader(contextReaderAt{
		ctx,
		window,
	}, 0, input.Size())
}

type matroskaReadWindow struct {
	source io.ReaderAt
	data   [maxMatroskaReadWindow]byte
	start  int64
	size   int
}

func (r *matroskaReadWindow) ReadAt(dst []byte, offset int64) (int, error) {
	if len(dst) == 0 || len(dst) > len(r.data) || offset < 0 {
		return r.source.ReadAt(dst, offset)
	}
	if offset >= r.start && offset-r.start <= int64(r.size-len(dst)) {
		return copy(dst, r.data[offset-r.start:r.size]), nil
	}
	// A packet payload may be behind the sequential EBML scan. Keep the
	// scan's read window when that payload is outside it.
	if r.size != 0 && offset < r.start {
		return r.source.ReadAt(dst, offset)
	}
	// Grow for nearby reads and restart small after skipping an interleaved
	// video block. Sparse files should only fetch a little around each seek.
	span := minMatroskaReadWindow
	if offset-r.start <= int64(r.size+minMatroskaReadWindow) {
		span = max(span, 2*r.size)
	}
	span = min(len(r.data), max(span, len(dst)))
	r.start = offset
	r.size, _ = r.source.ReadAt(r.data[:span], offset)
	if r.size < len(dst) {
		// Retry the exact span so a short prefetch cannot mask an input error.
		return r.source.ReadAt(dst, offset)
	}
	return copy(dst, r.data[:r.size]), nil
}
