// Package ebml reads Matroska and WebM headers, tags, and audio packets.
package ebml

import (
	"context"
	"errors"
	"io"
	"math/bits"
	"os"

	"github.com/BeatGlow/audio/internal/tagdata"
)

// Format identifies the Matroska container.
const Format = "Matroska"

// Signature is the leading EBML element ID used by Matroska and WebM.
const Signature = "\x1a\x45\xdf\xa3"

// MatchPrefix reports whether the prefix begins with the EBML header ID.
func MatchPrefix(prefix []byte) bool {
	return len(prefix) >= len(Signature) && string(prefix[:len(Signature)]) == Signature
}

// ErrUnsupported is returned when the container uses unsupported elements or audio tracks.
var ErrUnsupported = errors.New("matroska: unsupported container structure or audio track")

// ErrPacketCount indicates that the caller-defined limit on selected packets was reached.
var ErrPacketCount = errors.New("matroska: selected packet limit exceeded")

// ErrReadLimit also covers bounded container indexes and metadata.
var ErrReadLimit = errors.New("audio exceeds the compressed packet limit")

const (
	IDEBML    = 0x1a45dfa3
	IDSegment = 0x18538067
	IDCluster = 0x1f43b675
	IDTracks  = 0x1654ae6b
	IDTrack   = 0xae
	IDCodecID = 0x86

	// EBML and Matroska element IDs (RFC 8794 and RFC 9559).
	IDDocType                 = 0x4282
	IDTrackNumber             = 0xd7
	IDTrackType               = 0x83
	matroskaFlagEnabled       = 0xb9
	IDFlagDefault             = 0x88
	IDCodecPrivate            = 0x63a2
	IDCodecDelay              = 0x56aa
	matroskaContentEncodings  = 0x6d80
	IDAudio                   = 0xe1
	IDSamplingFrequency       = 0xb5
	IDOutputSamplingFrequency = 0x78b5
	IDChannels                = 0x9f
	IDBitDepth                = 0x6264
	IDSimpleBlock             = 0xa3
	IDBlockGroup              = 0xa0
	IDBlock                   = 0xa1
	IDDiscardPadding          = 0x75a2

	MaxHeader   = 4 << 20
	MaxElements = 8192
)

// Element describes the byte span of an EBML element.
type Element struct {
	id        uint64
	body, end int64
	unknown   bool
}

func readMatroskaTrackElement(source io.ReaderAt, offset, end int64, budget *int) (Element, error) {
	if *budget <= 0 {
		return Element{}, ErrReadLimit
	}
	(*budget)--
	element, err := ReadElement(source, offset, end)
	if err != nil {
		return Element{}, err
	}
	if element.unknown {
		return Element{}, ErrUnsupported
	}
	return element, nil
}

func findMatroskaTracks(source io.ReaderAt, size int64) (Element, int64, []Element, error) {
	header, err := ReadElement(source, 0, size)
	if err != nil || header.id != IDEBML || header.unknown || header.end > MaxHeader {
		return Element{}, 0, nil, ErrUnsupported
	}
	budget := MaxElements
	if !isMatroskaDocType(source, header, &budget) {
		return Element{}, 0, nil, ErrUnsupported
	}
	segment, err := ReadElement(source, header.end, size)
	if err != nil || segment.id != IDSegment {
		return Element{}, 0, nil, ErrUnsupported
	}
	var tables []Element
	for offset := segment.body; offset < segment.end && offset < MaxHeader && budget > 0; budget-- {
		element, err := ReadElement(source, offset, segment.end)
		if err != nil {
			return Element{}, 0, nil, err
		}
		if element.id == IDCluster {
			if len(tables) != 0 && element.body <= MaxHeader {
				return segment, offset, tables, nil
			}
			break
		}
		if element.unknown {
			break
		}
		if element.id == IDTracks && element.end <= MaxHeader {
			tables = append(tables, element)
		}
		offset = element.end
	}
	return Element{}, 0, nil, errors.New("matroska tracks must precede the first cluster within the header limit")
}

func matroskaRootElement(id uint64) bool {
	return id == IDEBML || id == IDSegment
}

// A segment-level element terminates an unknown-sized Cluster (RFC 8794).
// Global elements such as Void and CRC-32 do not terminate it.
func matroskaSegmentChild(id uint64) bool {
	switch id {
	case IDCluster, IDInfo, IDTracks, IDSeekHead, matroskaCues,
		IDTags, IDAttachments, matroskaChapters:
		return true
	default:
		return false
	}
}

// ReadElement reads the element header at offset within the supplied limit.
func ReadElement(source io.ReaderAt, offset, limit int64) (Element, error) {
	var header [12]byte
	return readMatroskaElementWithHeader(source, header[:], offset, limit)
}

func readMatroskaElementWithHeader(source io.ReaderAt, header []byte, offset, limit int64) (Element, error) {
	if offset < 0 || offset > limit || limit-offset < 2 {
		return Element{}, io.ErrUnexpectedEOF
	}
	n, err := source.ReadAt(header[:min(int64(len(header)), limit-offset)], offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return Element{}, err
	}
	return parseMatroskaElement(header[:n], offset, limit)
}

func parseMatroskaElement(data []byte, offset, limit int64) (Element, error) {
	id, idWidth := matroskaVINT(data, false)
	if idWidth == 0 || idWidth > 4 {
		return Element{}, io.ErrUnexpectedEOF
	}
	length, sizeWidth := matroskaVINT(data[idWidth:], true)
	if sizeWidth == 0 {
		return Element{}, io.ErrUnexpectedEOF
	}
	width := int64(idWidth + sizeWidth)
	if offset < 0 || offset > limit || width > limit-offset {
		return Element{}, io.ErrUnexpectedEOF
	}
	body := offset + width
	unknown := length == uint64(1)<<(7*sizeWidth)-1
	if unknown {
		return Element{
			id:      id,
			body:    body,
			end:     limit,
			unknown: true,
		}, nil
	}
	if length > uint64(limit-body) {
		return Element{}, io.ErrUnexpectedEOF
	}
	return Element{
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
	maxMatroskaRead = 16 << 20
	MaxPacket       = 1 << 20
	// Cover a small audio packet and the next element header after a sparse seek.
	minMatroskaReadWindow = 512
	maxMatroskaReadWindow = 16 << 10
)

// Local regular files can serve adjacent EBML headers and audio payloads
// from one read. Keep custom ReaderAt sources on their exact-read path.
// FileReadWindow adds read-ahead for file-backed playback within the section.
func FileReadWindow(ctx context.Context, input *io.SectionReader, source io.ReaderAt) *io.SectionReader {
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

// BodyOffset returns the offset at which the element payload begins.
func (e Element) BodyOffset() int64 { return e.body }

// EndOffset returns the first offset after the element.
func (e Element) EndOffset() int64 { return e.end }
