// Package header reads Monkey's Audio headers and tags.
package header

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/tag/id3/wire"
)

// Identifier is the registered Monkey's Audio codec name.
const Identifier = "APE"

// ErrUnsupported indicates a Monkey's Audio header outside the supported profiles.
var ErrUnsupported = errors.New("unsupported Monkey's Audio format")

const (
	apeMagic              = "MAC "
	apeFloatMagic         = "MACF"
	ModernVersion         = 3990
	DescriptorVersion     = 3980
	PredictorVersion      = 3930
	apeArchiveLastVersion = 3920
	ArchiveRangeVersion   = 3900
	LastUnsignedVersion   = 3830
	LastFullCRCVersion    = 3820
	apeSeekBitVersion     = 3800
	apeDescriptorBytes    = 52
	apeHeaderBytes        = 24
	apeMaxFrameBlocks     = 1179648
	MaxChannels           = 32

	ape8Bit         = 1 << 0
	apeFrameCRC     = 1 << 1
	apePeakLevel    = 1 << 2
	ape24Bit        = 1 << 3
	apeSeekElements = 1 << 4
	apeCreateWAVE   = 1 << 5
	apeAIFF         = 1 << 6
	apeFloatPCM     = 1 << 12
)

// Header contains the geometry and offsets needed by an APE decoder.
type Header struct {
	Version     int
	Rate        int
	Channels    int
	Depth       int
	Level       int
	flags       uint16
	FrameBlocks int64
	FinalBlocks int64
	Frames      int64
	SeekTable   int64
	SeekBits    int64
	WaveHeader  int64
	AudioStart  int64
	AudioEnd    int64
}

// MatchPrefix identifies an APE stream header.
func MatchPrefix(prefix []byte) bool {
	return len(prefix) >= 4 && (string(prefix[:4]) == apeMagic || string(prefix[:4]) == apeFloatMagic)
}

// PayloadAfterID3 finds APE following a bounded sequence of ID3v2 tags.
func PayloadAfterID3(file io.ReaderAt, size int64) (int64, bool) {
	var offset int64
	var prefix [wire.HeaderSize]byte
	const maxLeadingID3Tags = 8
	for range maxLeadingID3Tags + 1 {
		if size-offset < int64(len(prefix)) {
			break
		}
		if err := ReadAt(file, prefix[:], offset); err != nil {
			break
		}
		if offset != 0 && MatchPrefix(prefix[:]) {
			return offset, true
		}
		bytes, valid := wire.LeadingSize(prefix[:])
		if !valid || bytes > size-offset {
			break
		}
		offset += bytes
	}
	return 0, false
}

// SampleRate reads the source rate from an APE header. A malformed header returns zero.
func SampleRate(file io.ReaderAt) int {
	if info, err := Read(file, math.MaxInt64); err == nil {
		return info.Rate
	}
	return 0
}

// Read parses and validates an APE stream header.
func Read(file io.ReaderAt, size int64) (Header, error) {
	var prefix [6]byte
	if err := ReadAt(file, prefix[:], 0); err != nil {
		return Header{}, err
	}
	if !MatchPrefix(prefix[:]) {
		return Header{}, ErrUnsupported
	}
	version := int(binary.LittleEndian.Uint16(prefix[4:]))
	if version > apeArchiveLastVersion && version < PredictorVersion ||
		version > ModernVersion && version != 4110 {
		return Header{}, fmt.Errorf("%w: Monkey's Audio version %d", ErrUnsupported, version)
	}
	var (
		header Header
		err    error
	)
	if version < DescriptorVersion {
		header, err = readLegacyAPEHeader(file, size, version)
	} else {
		header, err = readAPEDescriptor(file, size)
	}
	if err != nil {
		return Header{}, err
	}
	header.Version = version
	if string(prefix[:4]) == apeFloatMagic {
		header.flags |= apeFloatPCM
	}
	if header.Level < 1000 || header.Level > 5000 || header.Level%1000 != 0 ||
		version < 3950 && header.Level == 5000 {
		return Header{}, fmt.Errorf("%w: Monkey's Audio compression level %d", ErrUnsupported, header.Level)
	}
	header.Level = header.Level/1000 - 1
	validDepth := header.Depth == 8 || header.Depth == 16 || header.Depth == 24 || header.Depth == 32
	if header.Channels < 1 || header.Channels > MaxChannels || !validDepth ||
		header.flags&apeFloatPCM != 0 && header.Depth != 32 ||
		version < ModernVersion && (header.Channels > 2 || header.Depth == 32) {
		return Header{}, fmt.Errorf("%w: Monkey's Audio %d channels at %d bits", ErrUnsupported, header.Channels, header.Depth)
	}
	if header.Rate <= 0 || header.Frames == 0 ||
		header.FrameBlocks < 1 || header.FrameBlocks > apeMaxFrameBlocks ||
		header.FinalBlocks < 1 || header.FinalBlocks > header.FrameBlocks {
		return Header{}, errors.New("invalid Monkey's Audio frame geometry")
	}
	if header.AudioEnd-header.AudioStart < header.MinimumFrameBytes() {
		return Header{}, io.ErrUnexpectedEOF
	}
	return header, nil
}

// UsesArchiveSampleSum reports whether the frame carries a legacy sample sum.
func (h Header) UsesArchiveSampleSum() bool {
	return h.Version < PredictorVersion && h.flags&apeFrameCRC == 0
}

// MinimumFrameBytes is the smallest supported frame for this stream.
func (h Header) MinimumFrameBytes() int64 {
	if h.UsesArchiveSampleSum() {
		if h.Version >= ArchiveRangeVersion {
			return 0
		}
		return 4
	}
	if ArchiveImplicitZero(h.Version) {
		return 4
	}
	return 6
}

// The descriptor and audio header can acquire additional fields without
// moving the fields present in the original 52- and 24-byte records.
func readAPEDescriptor(file io.ReaderAt, size int64) (Header, error) {
	var descriptor [apeDescriptorBytes]byte
	if err := ReadAt(file, descriptor[:], 0); err != nil {
		return Header{}, err
	}
	le := binary.LittleEndian
	descriptorBytes := int64(le.Uint32(descriptor[8:]))
	headerBytes := int64(le.Uint32(descriptor[12:]))
	seekBytes := int64(le.Uint32(descriptor[16:]))
	storedHeaderBytes := int64(le.Uint32(descriptor[20:]))
	frameBytes := le.Uint64(descriptor[24:])
	tailBytes := int64(le.Uint32(descriptor[32:]))
	if descriptorBytes < apeDescriptorBytes || headerBytes < apeHeaderBytes ||
		seekBytes%4 != 0 || frameBytes%4 != 0 {
		return Header{}, errors.New("invalid Monkey's Audio descriptor")
	}

	var header [apeHeaderBytes]byte
	if err := ReadAt(file, header[:], descriptorBytes); err != nil {
		return Header{}, err
	}
	seekTable := descriptorBytes + headerBytes
	waveHeader := seekTable + seekBytes
	audioStart := waveHeader + storedHeaderBytes
	if audioStart > size || tailBytes > size-audioStart || frameBytes > uint64(size-audioStart-tailBytes) {
		return Header{}, io.ErrUnexpectedEOF
	}
	frames := int64(le.Uint32(header[12:]))
	if frames > seekBytes/4 || frameBytes < uint64(frames)*6 {
		return Header{}, errors.New("invalid Monkey's Audio audio data size")
	}
	return Header{
		Rate:        int(le.Uint32(header[20:])),
		Channels:    int(le.Uint16(header[18:])),
		Depth:       int(le.Uint16(header[16:])),
		Level:       int(le.Uint16(header[:])),
		flags:       le.Uint16(header[2:]),
		FrameBlocks: int64(le.Uint32(header[4:])),
		FinalBlocks: int64(le.Uint32(header[8:])),
		Frames:      frames,
		SeekTable:   seekTable,
		WaveHeader:  waveHeader,
		AudioStart:  audioStart,
		AudioEnd:    audioStart + int64(frameBytes),
	}, nil
}

func readLegacyAPEHeader(file io.ReaderAt, size int64, version int) (Header, error) {
	var header [32]byte
	if err := ReadAt(file, header[:], 0); err != nil {
		return Header{}, err
	}
	le := binary.LittleEndian
	flags := le.Uint16(header[8:])
	frames := int64(le.Uint32(header[24:]))
	storedHeaderBytes := int64(le.Uint32(header[16:]))
	tailBytes := int64(le.Uint32(header[20:]))
	waveHeader := int64(len(header))
	if flags&apePeakLevel != 0 {
		waveHeader += 4
	}
	seekEntries := frames
	if flags&apeSeekElements != 0 {
		var count [4]byte
		if err := ReadAt(file, count[:], waveHeader); err != nil {
			return Header{}, err
		}
		seekEntries = int64(le.Uint32(count[:]))
		waveHeader += 4
	}
	if seekEntries < frames {
		return Header{}, errors.New("invalid legacy Monkey's Audio seek table size")
	}
	if flags&apeCreateWAVE != 0 {
		storedHeaderBytes = 0
	}
	seekTable := waveHeader + storedHeaderBytes
	audioStart := seekTable + 4*seekEntries
	var seekBits int64
	if version <= apeSeekBitVersion {
		seekBits = audioStart
		audioStart += seekEntries
	}
	end := size
	if size != math.MaxInt64 {
		if trailer, err := findAPETrailer(file, size); err == nil {
			end = trailer.start
		}
	}
	depth := 16
	switch {
	case flags&ape8Bit != 0:
		depth = 8
	case flags&ape24Bit != 0:
		depth = 24
	}
	level := int(le.Uint16(header[6:]))
	frameBlocks := int64(9216)
	switch {
	case version >= 3950:
		frameBlocks = 4 * 73728
	case version >= ArchiveRangeVersion || version >= 3800 && level == 4000:
		frameBlocks = 73728
	}
	return Header{
		Rate:        int(le.Uint32(header[12:])),
		Channels:    int(le.Uint16(header[10:])),
		Depth:       depth,
		Level:       level,
		flags:       flags,
		FrameBlocks: frameBlocks,
		FinalBlocks: int64(le.Uint32(header[28:])),
		Frames:      frames,
		SeekTable:   seekTable,
		SeekBits:    seekBits,
		WaveHeader:  waveHeader,
		AudioStart:  audioStart,
		AudioEnd:    end - tailBytes,
	}, nil
}

// FloatingPoint reports whether the samples are stored as float32.
func (h Header) FloatingPoint() bool { return h.flags&apeFloatPCM != 0 }

// StoredAIFF reports whether the embedded header uses AIFF layout.
func (h Header) StoredAIFF() bool { return h.flags&apeAIFF != 0 }

// ReadAt reads an APE field and reports a short read as unexpected EOF.
func ReadAt(file io.ReaderAt, dst []byte, offset int64) error {
	_, err := file.ReadAt(dst, offset)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// ArchiveImplicitZero reports whether the legacy residual planes are implicit.
func ArchiveImplicitZero(version int) bool {
	return version > 3890 && version < ArchiveRangeVersion
}
