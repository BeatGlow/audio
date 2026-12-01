// Package bitstream reads and writes Matroska and WebM audio containers.
package bitstream

import (
	"context"
	"errors"
	"io"
	"math/bits"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Format identifies the Matroska container.
const Format = "Matroska"

// Signature is the leading EBML element ID used by Matroska and WebM.
const Signature = "\x1a\x45\xdf\xa3"

// errPacketLimit also covers bounded container indexes and metadata.
var errPacketLimit = errors.New("audio exceeds the compressed packet limit")

const (
	matroskaEBML    = 0x1a45dfa3
	matroskaSegment = 0x18538067
	matroskaCluster = 0x1f43b675
	matroskaTracks  = 0x1654ae6b
	matroskaTrack   = 0xae
	matroskaCodecID = 0x86

	// EBML and Matroska element IDs (RFC 8794 and RFC 9559).
	matroskaDocType                 = 0x4282
	matroskaTrackNumber             = 0xd7
	matroskaTrackType               = 0x83
	matroskaFlagEnabled             = 0xb9
	matroskaFlagDefault             = 0x88
	matroskaCodecPrivate            = 0x63a2
	matroskaCodecDelay              = 0x56aa
	matroskaContentEncodings        = 0x6d80
	matroskaAudio                   = 0xe1
	matroskaSamplingFrequency       = 0xb5
	matroskaOutputSamplingFrequency = 0x78b5
	matroskaChannels                = 0x9f
	matroskaBitDepth                = 0x6264
	matroskaSimpleBlock             = 0xa3
	matroskaBlockGroup              = 0xa0
	matroskaBlock                   = 0xa1
	matroskaDiscardPadding          = 0x75a2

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

func findMatroskaTracks(source io.ReaderAt, size int64) (matroskaElement, int64, []matroskaElement, error) {
	header, err := readMatroskaElement(source, 0, size)
	if err != nil || header.id != matroskaEBML || header.unknown || header.end > maxMatroskaHeader {
		return matroskaElement{}, 0, nil, audio.ErrUnsupportedFormat
	}
	budget := maxMatroskaElements
	if !isMatroskaDocType(source, header, &budget) {
		return matroskaElement{}, 0, nil, audio.ErrUnsupportedFormat
	}
	segment, err := readMatroskaElement(source, header.end, size)
	if err != nil || segment.id != matroskaSegment {
		return matroskaElement{}, 0, nil, audio.ErrUnsupportedFormat
	}
	var tables []matroskaElement
	for offset := segment.body; offset < segment.end && offset < maxMatroskaHeader && budget > 0; budget-- {
		element, err := readMatroskaElement(source, offset, segment.end)
		if err != nil {
			return matroskaElement{}, 0, nil, err
		}
		if element.id == matroskaCluster {
			if len(tables) != 0 && element.body <= maxMatroskaHeader {
				return segment, offset, tables, nil
			}
			break
		}
		if element.unknown {
			break
		}
		if element.id == matroskaTracks && element.end <= maxMatroskaHeader {
			tables = append(tables, element)
		}
		offset = element.end
	}
	return matroskaElement{}, 0, nil, errors.New("matroska tracks must precede the first cluster within the header limit")
}

func matroskaRootElement(id uint64) bool {
	return id == matroskaEBML || id == matroskaSegment
}

// A segment-level element terminates an unknown-sized Cluster (RFC 8794).
// Global elements such as Void and CRC-32 do not terminate it.
func matroskaSegmentChild(id uint64) bool {
	switch id {
	case matroskaCluster, matroskaInfo, matroskaTracks, matroskaSeekHead, matroskaCues,
		matroskaTags, matroskaAttachments, matroskaChapters:
		return true
	default:
		return false
	}
}

func readMatroskaElement(source io.ReaderAt, offset, limit int64) (matroskaElement, error) {
	var header [12]byte
	return readMatroskaElementWithHeader(source, header[:], offset, limit)
}

func readMatroskaElementWithHeader(source io.ReaderAt, header []byte, offset, limit int64) (matroskaElement, error) {
	if offset < 0 || offset > limit || limit-offset < 2 {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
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
	width := int64(idWidth + sizeWidth)
	if offset < 0 || offset > limit || width > limit-offset {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	body := offset + width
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
	maxMatroskaRead   = 16 << 20
	maxMatroskaPacket = 1 << 20
	// Cover a small audio packet and the next element header after a sparse seek.
	minMatroskaReadWindow = 512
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
	return io.NewSectionReader(tagdata.WithReadContext(ctx, window), 0, input.Size())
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
