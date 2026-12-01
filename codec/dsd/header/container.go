// Package bitstream reads packed DSD and decodes it to PCM.
// Package header reads and validates DSD container geometry and tags.
package header

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

// ErrUnsupported indicates a DSD header outside the supported profiles.
var ErrUnsupported = errors.New("unsupported DSD format")

// Identifier is the registered DSD codec name.
const Identifier = "DSD"

// Format, DSDIFFFormat, and WavPackFormat identify the DSD containers.
const (
	Format        = "DSF"
	DSDIFFFormat  = "DSDIFF"
	WavPackFormat = "WavPack DSD"
)

// DSFSignature is the four-byte identifier at the start of a DSF file.
const DSFSignature = "DSD "

// DSDIFFPrefixSize covers the form and form type identifiers of DSDIFF.
const DSDIFFPrefixSize = 16

// MatchDSDIFF reports whether prefix is the beginning of a DSDIFF form.
func MatchDSDIFF(prefix []byte) bool {
	return len(prefix) >= DSDIFFPrefixSize && string(prefix[:4]) == "FRM8" && string(prefix[12:16]) == "DSD "
}

const (
	DSFBlockBytes = 4096
	MaxChannels   = 32
)

// Info describes the packed audio and channel identifiers in a DSD container.
type Info struct {
	DSFChannelType    uint32
	DFFChannelIDs     []string
	Channels          int
	Rate              int
	Samples           uint64 // One-bit Samples per channel.
	Data              int64
	DSTEnd            int64
	Compressed        bool
	Blocked, LSBFirst bool
}

// StreamContainer identifies DSF or DSDIFF without consuming its header.
func StreamContainer(stream *bufio.Reader, prefix []byte) (string, error) {
	if len(prefix) >= len(DSFSignature) && string(prefix[:4]) == DSFSignature {
		return Format, nil
	}
	form, err := stream.Peek(DSDIFFPrefixSize)
	if err != nil {
		return "", err
	}
	if !MatchDSDIFF(form) {
		return "", ErrUnsupported
	}
	return DSDIFFFormat, nil
}

// Read returns the geometry from a DSF or DSDIFF header.
func Read(file io.ReaderAt, size int64, container string) (Info, error) {
	var header Info
	var err error
	switch container {
	case Format:
		header, _, _, err = readDSFHeader(file, size)
	case DSDIFFFormat:
		header, err = readDFFHeader(file, size)
	default:
		return Info{}, ErrUnsupported
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return header, err
}

func readDSFHeader(file io.ReaderAt, size int64) (Info, int64, int64, error) {
	var prefix [28 + 52]byte
	if _, err := file.ReadAt(prefix[:], 0); err != nil {
		return Info{}, 0, 0, err
	}
	le := binary.LittleEndian
	fileSize, tagOffset := le.Uint64(prefix[12:]), le.Uint64(prefix[20:])
	format := prefix[28:]
	formatSize := le.Uint64(format[4:])
	if string(prefix[:4]) != "DSD " || le.Uint64(prefix[4:]) != 28 ||
		string(format[:4]) != "fmt " || formatSize < uint64(len(format)) ||
		fileSize < 28+52+12 || fileSize > math.MaxInt64 || formatSize > fileSize-28-12 {
		return Info{}, 0, 0, fmt.Errorf("%w: invalid DSF header", ErrUnsupported)
	}
	if le.Uint32(format[12:]) != 1 || le.Uint32(format[16:]) != 0 ||
		le.Uint32(format[44:]) != DSFBlockBytes {
		return Info{}, 0, 0, fmt.Errorf("%w: DSF version, encoding, or block size", ErrUnsupported)
	}
	channelType := le.Uint32(format[20:])
	channels := 0
	if channelType < 8 {
		channels = [8]int{0, 1, 2, 3, 4, 4, 5, 6}[channelType]
	}
	rate, order := le.Uint32(format[28:]), le.Uint32(format[32:])
	if channels == 0 || uint32(channels) != le.Uint32(format[24:]) ||
		!SupportedRate(rate) || (order != 1 && order != 8) {
		return Info{}, 0, 0, fmt.Errorf("%w: DSF rate, bit order, or channel layout", ErrUnsupported)
	}
	var chunk [12]byte
	offset := int64(28 + formatSize)
	if offset > size-int64(len(chunk)) {
		return Info{}, 0, 0, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(chunk[:], offset); err != nil {
		return Info{}, 0, 0, err
	}
	chunkSize := le.Uint64(chunk[4:])
	if string(chunk[:4]) != "data" || chunkSize < 12 || chunkSize > fileSize-uint64(offset) {
		return Info{}, 0, 0, fmt.Errorf("%w: invalid DSF data chunk", ErrUnsupported)
	}
	groupBytes := uint64(DSFBlockBytes * channels)
	samples := le.Uint64(format[36:])
	blocks := CeilDiv(samples, uint64(DSFBlockBytes)*8)
	if chunkSize > uint64(size-offset) || blocks > (chunkSize-12)/groupBytes {
		return Info{}, 0, 0, io.ErrUnexpectedEOF
	}
	// A malformed optional tag pointer should not prevent playback.
	if tagOffset < uint64(offset)+chunkSize || tagOffset >= fileSize {
		tagOffset = 0
	}
	return Info{
		DSFChannelType: channelType, Channels: channels, Rate: int(rate), Samples: samples, Data: offset + 12,
		Blocked: true, LSBFirst: order == 1,
	}, int64(tagOffset), int64(fileSize), nil
}

func dffFormEnd(file io.ReaderAt, size int64) (int64, error) {
	var prefix [16]byte
	if size < int64(len(prefix)) {
		return 0, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(prefix[:], 0); err != nil {
		return 0, err
	}
	length := binary.BigEndian.Uint64(prefix[4:])
	if string(prefix[:4]) != "FRM8" || string(prefix[12:]) != "DSD " || length < 4 {
		return 0, fmt.Errorf("%w: invalid DSDIFF form", ErrUnsupported)
	}
	if length > uint64(size-12) {
		return 0, io.ErrUnexpectedEOF
	}
	return 12 + int64(length), nil
}

// Chunk gives the payload and next chunk offsets in DSDIFF.
type Chunk struct {
	Name             string
	Start, End, Next int64
}

// ReadChunk reads a bounded DSDIFF chunk header.
func ReadChunk(file io.ReaderAt, offset, end int64) (Chunk, error) {
	var prefix [12]byte
	if offset > end-int64(len(prefix)) {
		return Chunk{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(prefix[:], offset); err != nil {
		return Chunk{}, err
	}
	start := offset + int64(len(prefix))
	length := binary.BigEndian.Uint64(prefix[4:])
	if length > uint64(end-start) || length+length%2 > uint64(end-start) {
		return Chunk{}, io.ErrUnexpectedEOF
	}
	chunkEnd := start + int64(length)
	return Chunk{Name: string(prefix[:4]), Start: start, End: chunkEnd, Next: chunkEnd + int64(length%2)}, nil
}

func readDFFHeader(file io.ReaderAt, size int64) (Info, error) {
	end, err := dffFormEnd(file, size)
	if err != nil {
		return Info{}, err
	}
	var header Info
	for offset := int64(16); offset < end; {
		chunk, err := ReadChunk(file, offset, end)
		if err != nil {
			return Info{}, err
		}
		switch chunk.Name {
		case "PROP":
			header, err = readDFFProperties(file, chunk)
			if err != nil {
				return Info{}, err
			}
		case "DST ":
			return readDSTForm(file, chunk, header)
		case "DSD ":
			channels := int64(header.Channels)
			length := chunk.End - chunk.Start
			if header.Compressed || header.Rate == 0 || channels == 0 || length%channels != 0 {
				return Info{}, fmt.Errorf("%w: invalid DSDIFF sample geometry", ErrUnsupported)
			}
			if uint64(length/channels) > math.MaxUint64/8 {
				return Info{}, fmt.Errorf("%w: DSDIFF sample count overflow", ErrUnsupported)
			}
			header.Data = chunk.Start
			header.Samples = uint64(length/channels) * 8
			return header, nil
		}
		offset = chunk.Next
	}
	return Info{}, fmt.Errorf("%w: missing DSDIFF sound data", ErrUnsupported)
}

func readDFFProperties(file io.ReaderAt, prop Chunk) (Info, error) {
	var word [4]byte
	if prop.End-prop.Start < int64(len(word)) {
		return Info{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(word[:], prop.Start); err != nil {
		return Info{}, err
	}
	if string(word[:]) != "SND " {
		return Info{}, fmt.Errorf("%w: DSDIFF property type", ErrUnsupported)
	}
	var header Info
	var compression bool
	for offset := prop.Start + 4; offset < prop.End; {
		chunk, err := ReadChunk(file, offset, prop.End)
		if err != nil {
			return Info{}, err
		}
		switch chunk.Name {
		case "FS  ", "CMPR":
			if chunk.End-chunk.Start < int64(len(word)) {
				return Info{}, io.ErrUnexpectedEOF
			}
			if _, err := file.ReadAt(word[:], chunk.Start); err != nil {
				return Info{}, err
			}
			if chunk.Name == "FS  " {
				rate := binary.BigEndian.Uint32(word[:])
				if !SupportedRate(rate) {
					return Info{}, fmt.Errorf("%w: DSDIFF rate %d", ErrUnsupported, rate)
				}
				header.Rate = int(rate)
			} else {
				switch string(word[:]) {
				case "DSD ":
					header.Compressed = false
				case "DST ":
					header.Compressed = true
				default:
					return Info{}, fmt.Errorf("%w: DSDIFF compression %q", ErrUnsupported, word)
				}
				compression = true
			}
		case "CHNL":
			header.DFFChannelIDs, err = readDFFChannels(file, chunk)
			if err != nil {
				return Info{}, err
			}
			header.Channels = len(header.DFFChannelIDs)
		}
		offset = chunk.Next
	}
	if !compression {
		return Info{}, fmt.Errorf("%w: missing DSDIFF compression type", ErrUnsupported)
	}
	return header, nil
}

func readDFFChannels(file io.ReaderAt, chunk Chunk) ([]string, error) {
	var data [2 + 4*MaxChannels]byte
	if chunk.End-chunk.Start < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(data[:2], chunk.Start); err != nil {
		return nil, err
	}
	count := int(binary.BigEndian.Uint16(data[:2]))
	if count < 1 || count > MaxChannels || int64(2+4*count) > chunk.End-chunk.Start {
		return nil, fmt.Errorf("%w: invalid DSDIFF channel count %d", ErrUnsupported, count)
	}
	if _, err := file.ReadAt(data[2:2+4*count], chunk.Start+2); err != nil {
		return nil, err
	}
	ids := make([]string, count)
	for ch := range count {
		ids[ch] = string(data[2+4*ch : 6+4*ch])
	}
	return ids, nil
}

// SupportedRate reports whether rate is a supported DSD64 through DSD1024 clock.
func SupportedRate(rate uint32) bool {
	for _, base := range [...]uint32{44100 * 64, 48000 * 64} {
		if rate%base == 0 {
			multiple := rate / base
			return multiple > 0 && multiple <= 16 && multiple&(multiple-1) == 0
		}
	}
	return false
}

// CeilDiv divides n by a positive divisor and rounds up.
func CeilDiv(n, divisor uint64) uint64 {
	count := n / divisor
	if n%divisor != 0 {
		count++
	}
	return count
}

// ReadTags scans a DSF or DSDIFF container for embedded ID3 tags.
func ReadTags(file io.ReaderAt, size int64, container string) (tagdata.Result, error) {
	if container == Format {
		_, tags, end, err := readDSFHeader(file, size)
		if err != nil || tags == 0 {
			return tagdata.Result{}, err
		}
		length := min(end, size) - tags
		if length <= 0 {
			return tagdata.Result{}, io.ErrUnexpectedEOF
		}
		return wire.ReadTags(io.NewSectionReader(file, tags, length), length)
	}
	end, err := dffFormEnd(file, size)
	if err != nil {
		return tagdata.Result{}, err
	}
	for offset := int64(16); offset < end; {
		chunk, err := ReadChunk(file, offset, end)
		if err != nil {
			return tagdata.Result{}, err
		}
		if chunk.Name == "ID3 " {
			length := chunk.End - chunk.Start
			return wire.ReadTags(io.NewSectionReader(file, chunk.Start, length), length)
		}
		offset = chunk.Next
	}
	return tagdata.Result{}, nil
}

// SampleRate reads the DSD bit rate from a DSF or DSDIFF header.
func SampleRate(file io.ReaderAt, size int64, container string) int {
	header, err := Read(file, size, container)
	if err != nil {
		return 0
	}
	return header.Rate
}

const (
	sacdRate            = 2822400
	sacdFramesPerSecond = 75
	// DSTFrameBytes is the packed byte count per channel after expanding one frame.
	DSTFrameBytes = sacdRate / sacdFramesPerSecond / 8
)

func readDSTForm(file io.ReaderAt, chunk Chunk, header Info) (Info, error) {
	if !header.Compressed || header.Rate != sacdRate || header.Channels < 1 || header.Channels > 6 {
		return Info{}, fmt.Errorf("%w: DST requires DSD64 and 1 to 6 channels", ErrUnsupported)
	}
	info, err := ReadChunk(file, chunk.Start, chunk.End)
	if err != nil {
		return Info{}, err
	}
	var data [6]byte
	if info.Name != "FRTE" || info.End-info.Start != int64(len(data)) {
		return Info{}, fmt.Errorf("%w: invalid DSDIFF DST frame information", ErrUnsupported)
	}
	if _, err := file.ReadAt(data[:], info.Start); err != nil {
		return Info{}, err
	}
	if binary.BigEndian.Uint16(data[4:]) != sacdFramesPerSecond {
		return Info{}, fmt.Errorf("%w: unsupported DST frame rate", ErrUnsupported)
	}
	header.Samples = uint64(binary.BigEndian.Uint32(data[:])) * DSTFrameBytes * 8
	header.Data, header.DSTEnd = info.Next, chunk.End
	return header, nil
}
