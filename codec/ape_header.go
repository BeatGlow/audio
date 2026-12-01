package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
)

const (
	apeMagic               = "MAC "
	apeFloatMagic          = "MACF"
	apeModernVersion       = 3990
	apeDescriptorVersion   = 3980
	apePredictorVersion    = 3930
	apeArchiveLastVersion  = 3920
	apeArchiveRangeVersion = 3900
	apeLastUnsignedVersion = 3830
	apeLastFullCRCVersion  = 3820
	apeSeekBitVersion      = 3800
	apeDescriptorBytes     = 52
	apeHeaderBytes         = 24
	apeMaxFrameBlocks      = 1179648
	apeMaxChannels         = 32

	ape8Bit         = 1 << 0
	apeFrameCRC     = 1 << 1
	apePeakLevel    = 1 << 2
	ape24Bit        = 1 << 3
	apeSeekElements = 1 << 4
	apeCreateWAVE   = 1 << 5
	apeAIFF         = 1 << 6
	apeFloatPCM     = 1 << 12
)

type apeHeader struct {
	version     int
	rate        int
	channels    int
	depth       int
	level       int
	flags       uint16
	frameBlocks int64
	finalBlocks int64
	frames      int64
	seekTable   int64
	seekBits    int64
	waveHeader  int64
	audioStart  int64
	audioEnd    int64
}

func apeSignature(prefix []byte) bool {
	return len(prefix) >= 4 && (string(prefix[:4]) == apeMagic || string(prefix[:4]) == apeFloatMagic)
}

// A seekable ID3-prefixed APE must win over the generic AAC and MP3 ID3
// probes so its registered format is still reported as APE.
func isLeadingID3APE(source io.Reader) bool {
	seeker, ok := source.(io.ReadSeeker)
	if !ok {
		return false
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil || start < 0 {
		return false
	}
	reader, ok := source.(io.ReaderAt)
	if !ok {
		defer func() { _, _ = seeker.Seek(start, io.SeekStart) }()
		reader = seekerAt{seeker}
	}
	_, ok = apeAfterID3(io.NewSectionReader(reader, start, math.MaxInt64-start), math.MaxInt64-start)
	return ok
}

func apeAfterID3(file io.ReaderAt, size int64) (int64, bool) {
	var offset int64
	var prefix [mp3.ID3HeaderSize]byte
	for range maxLeadingID3Tags + 1 {
		if size-offset < int64(len(prefix)) {
			break
		}
		if err := apeReadAt(file, prefix[:], offset); err != nil {
			break
		}
		if offset != 0 && apeSignature(prefix[:]) {
			return offset, true
		}
		bytes, valid := mp3.LeadingID3v2Size(prefix[:])
		if !valid || bytes > size-offset {
			break
		}
		offset += bytes
	}
	return 0, false
}

func inspectAPE(file io.ReaderAt, size, offset int64) audioFileHeader {
	result := audioFileHeader{kind: audioFileAPE, format: SourceFormat{Codec: CodecAPE}, offset: offset}
	if offset != 0 {
		file = io.NewSectionReader(file, offset, size-offset)
	}
	if info, err := readAPEHeader(file, math.MaxInt64); err == nil {
		result.format.SampleRateHz = info.rate
	}
	return result
}

func readAPEHeader(file io.ReaderAt, size int64) (apeHeader, error) {
	var prefix [6]byte
	if err := apeReadAt(file, prefix[:], 0); err != nil {
		return apeHeader{}, err
	}
	if !apeSignature(prefix[:]) {
		return apeHeader{}, audio.ErrUnsupportedFormat
	}
	version := int(binary.LittleEndian.Uint16(prefix[4:]))
	if version > apeArchiveLastVersion && version < apePredictorVersion ||
		version > apeModernVersion && version != 4110 {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio version %d", audio.ErrUnsupportedFormat, version)
	}
	var (
		header apeHeader
		err    error
	)
	if version < apeDescriptorVersion {
		header, err = readLegacyAPEHeader(file, size, version)
	} else {
		header, err = readAPEDescriptor(file, size)
	}
	if err != nil {
		return apeHeader{}, err
	}
	header.version = version
	if string(prefix[:4]) == apeFloatMagic {
		header.flags |= apeFloatPCM
	}
	if header.level < 1000 || header.level > 5000 || header.level%1000 != 0 ||
		version < 3950 && header.level == 5000 {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio compression level %d", audio.ErrUnsupportedFormat, header.level)
	}
	header.level = header.level/1000 - 1
	if version < apePredictorVersion && !apeArchiveSupported(version, header.level) {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio version %d compression level %d",
			audio.ErrUnsupportedFormat, version, (header.level+1)*1000)
	}
	validDepth := header.depth == 8 || header.depth == 16 || header.depth == 24 || header.depth == 32
	if header.channels < 1 || header.channels > apeMaxChannels || !validDepth ||
		header.flags&apeFloatPCM != 0 && header.depth != 32 ||
		version < apeModernVersion && (header.channels > 2 || header.depth == 32) {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio %d channels at %d bits", audio.ErrUnsupportedFormat, header.channels, header.depth)
	}
	if header.rate <= 0 || header.frames == 0 ||
		header.frameBlocks < 1 || header.frameBlocks > apeMaxFrameBlocks ||
		header.finalBlocks < 1 || header.finalBlocks > header.frameBlocks {
		return apeHeader{}, errors.New("invalid Monkey's Audio frame geometry")
	}
	if header.audioEnd-header.audioStart < header.minimumFrameBytes() {
		return apeHeader{}, io.ErrUnexpectedEOF
	}
	return header, nil
}

func (h apeHeader) usesArchiveSampleSum() bool {
	return h.version < apePredictorVersion && h.flags&apeFrameCRC == 0
}

func (h apeHeader) minimumFrameBytes() int64 {
	if h.usesArchiveSampleSum() {
		if h.version >= apeArchiveRangeVersion {
			return 0
		}
		return 4
	}
	if apeArchiveImplicitZero(h.version) {
		return 4
	}
	return 6
}

func apeArchiveSupported(version, level int) bool {
	switch level {
	case 0, 1:
		return true
	case 2, 3:
		return version < 3600 || version >= 3800
	default:
		return false
	}
}

// The descriptor and audio header can acquire additional fields without
// moving the fields present in the original 52- and 24-byte records.
func readAPEDescriptor(file io.ReaderAt, size int64) (apeHeader, error) {
	var descriptor [apeDescriptorBytes]byte
	if err := apeReadAt(file, descriptor[:], 0); err != nil {
		return apeHeader{}, err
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
		return apeHeader{}, errors.New("invalid Monkey's Audio descriptor")
	}

	var header [apeHeaderBytes]byte
	if err := apeReadAt(file, header[:], descriptorBytes); err != nil {
		return apeHeader{}, err
	}
	seekTable := descriptorBytes + headerBytes
	waveHeader := seekTable + seekBytes
	audioStart := waveHeader + storedHeaderBytes
	if audioStart > size || tailBytes > size-audioStart || frameBytes > uint64(size-audioStart-tailBytes) {
		return apeHeader{}, io.ErrUnexpectedEOF
	}
	frames := int64(le.Uint32(header[12:]))
	if frames > seekBytes/4 || frameBytes < uint64(frames)*6 {
		return apeHeader{}, errors.New("invalid Monkey's Audio audio data size")
	}
	return apeHeader{
		rate:        int(le.Uint32(header[20:])),
		channels:    int(le.Uint16(header[18:])),
		depth:       int(le.Uint16(header[16:])),
		level:       int(le.Uint16(header[:])),
		flags:       le.Uint16(header[2:]),
		frameBlocks: int64(le.Uint32(header[4:])),
		finalBlocks: int64(le.Uint32(header[8:])),
		frames:      frames,
		seekTable:   seekTable,
		waveHeader:  waveHeader,
		audioStart:  audioStart,
		audioEnd:    audioStart + int64(frameBytes),
	}, nil
}

func readLegacyAPEHeader(file io.ReaderAt, size int64, version int) (apeHeader, error) {
	var header [32]byte
	if err := apeReadAt(file, header[:], 0); err != nil {
		return apeHeader{}, err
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
		if err := apeReadAt(file, count[:], waveHeader); err != nil {
			return apeHeader{}, err
		}
		seekEntries = int64(le.Uint32(count[:]))
		waveHeader += 4
	}
	if seekEntries < frames {
		return apeHeader{}, errors.New("invalid legacy Monkey's Audio seek table size")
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
	case version >= apeArchiveRangeVersion || version >= 3800 && level == 4000:
		frameBlocks = 73728
	}
	return apeHeader{
		rate:        int(le.Uint32(header[12:])),
		channels:    int(le.Uint16(header[10:])),
		depth:       depth,
		level:       level,
		flags:       flags,
		frameBlocks: frameBlocks,
		finalBlocks: int64(le.Uint32(header[28:])),
		frames:      frames,
		seekTable:   seekTable,
		seekBits:    seekBits,
		waveHeader:  waveHeader,
		audioStart:  audioStart,
		audioEnd:    end - tailBytes,
	}, nil
}

func (h apeHeader) layout(ctx context.Context, file io.ReaderAt) audio.Layout {
	end := h.audioStart
	if h.version < apeDescriptorVersion {
		end = h.seekTable
	}
	if size := end - h.waveHeader; size >= 12 {
		stored := io.NewSectionReader(file, h.waveHeader, size)
		if h.flags&apeAIFF != 0 {
			var chunk [aiff.MaxChannelChunkSize]byte
			n := mediaChunk(stored, stored.Size(), aiff.ChannelChunk, binary.BigEndian, chunk[:])
			if layout := aiff.DecodeLayout(chunk[:n], h.channels); layout != nil {
				return layout
			}
			return defaultAIFFLayout(h.channels)
		}
		// The embedded WAVE header terminates at the start of its PCM
		// chunk. Open reads the layout without requiring that PCM.
		if decoder, err := iffchunks.Open(ctx, stored); err == nil {
			if channels, _ := decoder.Format(); channels == h.channels {
				return audio.LayoutFromMask(channels, decoder.ChannelMask())
			}
		}
	}
	return audio.LayoutFromMask(h.channels, 0)
}
