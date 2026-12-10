package matroska

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Element IDs of EBML (RFC 8794) and Matroska (RFC 9559).
const (
	idEBML    = 0x1a45dfa3
	idDocType = 0x4282

	idSegment     = 0x18538067
	idSeekHead    = 0x114d9b74
	idInfo        = 0x1549a966
	idTracks      = 0x1654ae6b
	idCluster     = 0x1f43b675
	idCues        = 0x1c53bb6b
	idChapters    = 0x1043a770
	idTags        = 0x1254c367
	idAttachments = 0x1941a469

	idTimestampScale = 0x2ad7b1
	idDuration       = 0x4489
	idTitle          = 0x7ba9
	idMuxingApp      = 0x4d80
	idWritingApp     = 0x5741

	idTrackEntry          = 0xae
	idTrackNumber         = 0xd7
	idTrackUID            = 0x73c5
	idTrackType           = 0x83
	idFlagEnabled         = 0xb9
	idFlagDefault         = 0x88
	idFlagLacing          = 0x9c
	idDefaultDuration     = 0x23e383
	idCodecID             = 0x86
	idCodecPrivate        = 0x63a2
	idCodecDelay          = 0x56aa
	idSeekPreRoll         = 0x56bb
	idContentEncodings    = 0x6d80
	idAudio               = 0xe1
	idSamplingFrequency   = 0xb5
	idChannels            = 0x9f
	idBitDepth            = 0x6264
	idTimestamp           = 0xe7
	idSimpleBlock         = 0xa3
	idBlockGroup          = 0xa0
	idBlock               = 0xa1
	idBlockDuration       = 0x9b
	idReferenceBlock      = 0xfb
	idDiscardPadding      = 0x75a2
	idCuePoint            = 0xbb
	idCueTime             = 0xb3
	idCueTrackPositions   = 0xb7
	idCueTrack            = 0xf7
	idCueClusterPosition  = 0xf1
	idTag                 = 0x7373
	idTargets             = 0x63c0
	idTargetTypeValue     = 0x68ca
	idTagTrackUID         = 0x63c5
	idTagEditionUID       = 0x63c9
	idTagChapterUID       = 0x63c4
	idTagAttachmentUID    = 0x63c6
	idSimpleTag           = 0x67c8
	idTagName             = 0x45a3
	idTagString           = 0x4487
	idTagLanguage         = 0x447a
	idTagLanguageBCP47    = 0x447b
	idAttachedFile        = 0x61a7
	idFileDescription     = 0x467e
	idFileName            = 0x466e
	idFileMediaType       = 0x4660
	idFileData            = 0x465c
	idEBMLVersion         = 0x4286
	idEBMLReadVersion     = 0x42f7
	idEBMLMaxIDLength     = 0x42f2
	idEBMLMaxSizeLength   = 0x42f3
	idDocTypeVersion      = 0x4287
	idDocTypeReadVersion  = 0x4285
	trackTypeAudio        = 2
	defaultTimestampScale = 1_000_000
)

// Limits that bound the work and memory a hostile file can cause.
const (
	maxHeaderElement = 4 << 20  // Largest Info or Tracks body.
	maxIndexElement  = 16 << 20 // Largest Cues or Tags body.
	maxBlock         = 16 << 20 // Largest block body.
	maxPacket        = 1 << 20  // Largest packet a muxer writes.
	maxElements      = 8192     // Header elements parsed per element.
	maxWalk          = 1 << 22  // Top-level elements visited while indexing.
	maxScan          = 1 << 20  // Elements skipped to find one packet.
	maxTagElements   = 65536
	maxTagText       = 1 << 20
	maxTagDepth      = 8
	maxAttachments   = 4096
	maxTracks        = 126
)

var (
	errTruncated = io.ErrUnexpectedEOF
	errLimit     = errors.New("matroska: structure exceeds a size limit")
	errBadHeader = media.Corruptf("matroska: invalid EBML element header")
)

// elementHeader decodes the ID and size at the start of b. n is the length of
// the header. Unknown sizes, all value bits set, report unknown.
func elementHeader(b []byte) (id uint64, size int64, unknown bool, n int, err error) {
	if len(b) == 0 {
		return 0, 0, false, 0, errTruncated
	}
	if b[0] == 0 {
		return 0, 0, false, 0, errBadHeader
	}
	idWidth := bits.LeadingZeros8(b[0]) + 1
	if idWidth > 4 {
		return 0, 0, false, 0, errBadHeader
	}
	if len(b) < idWidth+1 {
		return 0, 0, false, 0, errTruncated
	}
	for _, c := range b[:idWidth] {
		id = id<<8 | uint64(c)
	}
	first := b[idWidth]
	if first == 0 {
		return 0, 0, false, 0, errBadHeader
	}
	sizeWidth := bits.LeadingZeros8(first) + 1
	if len(b) < idWidth+sizeWidth {
		return 0, 0, false, 0, errTruncated
	}
	value := uint64(first) & (0xff >> sizeWidth)
	allOnes := value == 0xff>>sizeWidth
	for _, c := range b[idWidth+1 : idWidth+sizeWidth] {
		value = value<<8 | uint64(c)
		allOnes = allOnes && c == 0xff
	}
	if allOnes {
		return id, 0, true, idWidth + sizeWidth, nil
	}
	if value > math.MaxInt64 {
		return 0, 0, false, 0, errBadHeader
	}
	return id, int64(value), false, idWidth + sizeWidth, nil
}

// readVint decodes a variable-length integer with its length marker removed.
// It returns the width of the encoding, zero when b is too short or invalid.
func readVint(b []byte) (value uint64, width int) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0
	}
	width = bits.LeadingZeros8(b[0]) + 1
	if width > len(b) {
		return 0, 0
	}
	value = uint64(b[0]) & (0xff >> width)
	for _, c := range b[1:width] {
		value = value<<8 | uint64(c)
	}
	return value, width
}

// uintValue reads an unsigned integer element body of up to eight bytes.
func uintValue(b []byte) (uint64, error) {
	if len(b) > 8 {
		return 0, fmt.Errorf("matroska: integer element of %d bytes", len(b))
	}
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v, nil
}

// intValue reads a signed integer element body of up to eight bytes.
func intValue(b []byte) (int64, error) {
	v, err := uintValue(b)
	if err != nil || len(b) == 0 {
		return 0, err
	}
	shift := 64 - 8*uint(len(b))
	return int64(v<<shift) >> shift, nil
}

// floatValue reads a four or eight byte float element body.
func floatValue(b []byte) (float64, error) {
	switch len(b) {
	case 0:
		return 0, nil
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b))), nil
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
	}
	return 0, fmt.Errorf("matroska: float element of %d bytes", len(b))
}

// children calls fn for each child element of a master element body held in
// memory. An element of unknown size runs to the end of the body.
func children(body []byte, fn func(id uint64, data []byte) error) error {
	for len(body) > 0 {
		id, size, unknown, n, err := elementHeader(body)
		if err != nil {
			return err
		}
		body = body[n:]
		if unknown || size > int64(len(body)) {
			if !unknown {
				return errTruncated
			}
			size = int64(len(body))
		}
		if err := fn(id, body[:size]); err != nil {
			return err
		}
		body = body[size:]
	}
	return nil
}

// scale returns x*num/den rounded to nearest, halves away from zero, in
// 128-bit arithmetic. It saturates on overflow.
func scale(x int64, num, den uint64) int64 {
	if x == 0 || num == 0 || den == 0 {
		return 0
	}
	q, ok := audio.Rescale(x, num, den, audio.RoundNearest)
	if !ok {
		if x < 0 {
			return math.MinInt64 + 1
		}
		return math.MaxInt64
	}
	return q
}

// scaleFloor is scale rounded toward negative infinity for nonnegative x.
func scaleFloor(x int64, num, den uint64) int64 {
	if x <= 0 || num == 0 || den == 0 {
		return 0
	}
	q, ok := audio.Rescale(x, num, den, audio.RoundDown)
	if !ok {
		return math.MaxInt64
	}
	return q
}
