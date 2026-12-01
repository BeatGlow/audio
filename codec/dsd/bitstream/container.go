// Package bitstream reads packed DSD and decodes it to PCM.
package bitstream

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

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
	dsfBlockBytes  = 4096
	maxDSDChannels = 32
)

type dsdHeader struct {
	layout            audio.Layout
	rate              int
	samples           uint64 // One-bit samples per channel.
	data              int64
	dstEnd            int64
	compressed        bool
	blocked, lsbFirst bool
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
		return "", audio.ErrUnsupportedFormat
	}
	return DSDIFFFormat, nil
}

func readDSDHeader(file io.ReaderAt, size int64, container string) (dsdHeader, error) {
	var header dsdHeader
	var err error
	switch container {
	case Format:
		header, _, _, err = readDSFHeader(file, size)
	case DSDIFFFormat:
		header, err = readDFFHeader(file, size)
	default:
		return dsdHeader{}, audio.ErrUnsupportedFormat
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return header, err
}

func readDSFHeader(file io.ReaderAt, size int64) (dsdHeader, int64, int64, error) {
	var prefix [28 + 52]byte
	if _, err := file.ReadAt(prefix[:], 0); err != nil {
		return dsdHeader{}, 0, 0, err
	}
	le := binary.LittleEndian
	fileSize, tagOffset := le.Uint64(prefix[12:]), le.Uint64(prefix[20:])
	format := prefix[28:]
	formatSize := le.Uint64(format[4:])
	if string(prefix[:4]) != "DSD " || le.Uint64(prefix[4:]) != 28 ||
		string(format[:4]) != "fmt " || formatSize < uint64(len(format)) ||
		fileSize < 28+52+12 || fileSize > math.MaxInt64 || formatSize > fileSize-28-12 {
		return dsdHeader{}, 0, 0, fmt.Errorf("%w: invalid DSF header", audio.ErrUnsupportedFormat)
	}
	if le.Uint32(format[12:]) != 1 || le.Uint32(format[16:]) != 0 ||
		le.Uint32(format[44:]) != dsfBlockBytes {
		return dsdHeader{}, 0, 0, fmt.Errorf("%w: DSF version, encoding, or block size", audio.ErrUnsupportedFormat)
	}
	layout := dsfLayout(le.Uint32(format[20:]))
	rate, order := le.Uint32(format[28:]), le.Uint32(format[32:])
	if len(layout) == 0 || uint32(len(layout)) != le.Uint32(format[24:]) ||
		!supportedDSDRate(rate) || (order != 1 && order != 8) {
		return dsdHeader{}, 0, 0, fmt.Errorf("%w: DSF rate, bit order, or channel layout", audio.ErrUnsupportedFormat)
	}
	var chunk [12]byte
	offset := int64(28 + formatSize)
	if offset > size-int64(len(chunk)) {
		return dsdHeader{}, 0, 0, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(chunk[:], offset); err != nil {
		return dsdHeader{}, 0, 0, err
	}
	chunkSize := le.Uint64(chunk[4:])
	if string(chunk[:4]) != "data" || chunkSize < 12 || chunkSize > fileSize-uint64(offset) {
		return dsdHeader{}, 0, 0, fmt.Errorf("%w: invalid DSF data chunk", audio.ErrUnsupportedFormat)
	}
	groupBytes := uint64(dsfBlockBytes * len(layout))
	samples := le.Uint64(format[36:])
	blocks := ceilDSD(samples, uint64(dsfBlockBytes)*8)
	if chunkSize > uint64(size-offset) || blocks > (chunkSize-12)/groupBytes {
		return dsdHeader{}, 0, 0, io.ErrUnexpectedEOF
	}
	// A malformed optional tag pointer should not prevent playback.
	if tagOffset < uint64(offset)+chunkSize || tagOffset >= fileSize {
		tagOffset = 0
	}
	return dsdHeader{
		layout: layout, rate: int(rate), samples: samples, data: offset + 12,
		blocked: true, lsbFirst: order == 1,
	}, int64(tagOffset), int64(fileSize), nil
}

func dsfLayout(kind uint32) audio.Layout {
	switch kind {
	case 1:
		return audio.MonoLayout
	case 2:
		return audio.StereoLayout
	case 3:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}
	case 4:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight}
	case 5:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer}
	case 6:
		return audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackLeft, audio.BackRight}
	case 7:
		return audio.Surround51Layout
	default:
		return nil
	}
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
		return 0, fmt.Errorf("%w: invalid DSDIFF form", audio.ErrUnsupportedFormat)
	}
	if length > uint64(size-12) {
		return 0, io.ErrUnexpectedEOF
	}
	return 12 + int64(length), nil
}

type dffChunk struct {
	name             string
	start, end, next int64
}

func readDFFChunk(file io.ReaderAt, offset, end int64) (dffChunk, error) {
	var prefix [12]byte
	if offset > end-int64(len(prefix)) {
		return dffChunk{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(prefix[:], offset); err != nil {
		return dffChunk{}, err
	}
	start := offset + int64(len(prefix))
	length := binary.BigEndian.Uint64(prefix[4:])
	if length > uint64(end-start) || length+length%2 > uint64(end-start) {
		return dffChunk{}, io.ErrUnexpectedEOF
	}
	chunkEnd := start + int64(length)
	return dffChunk{name: string(prefix[:4]), start: start, end: chunkEnd, next: chunkEnd + int64(length%2)}, nil
}

func readDFFHeader(file io.ReaderAt, size int64) (dsdHeader, error) {
	end, err := dffFormEnd(file, size)
	if err != nil {
		return dsdHeader{}, err
	}
	var header dsdHeader
	for offset := int64(16); offset < end; {
		chunk, err := readDFFChunk(file, offset, end)
		if err != nil {
			return dsdHeader{}, err
		}
		switch chunk.name {
		case "PROP":
			header, err = readDFFProperties(file, chunk)
			if err != nil {
				return dsdHeader{}, err
			}
		case "DST ":
			return readDSTForm(file, chunk, header)
		case "DSD ":
			channels := int64(len(header.layout))
			length := chunk.end - chunk.start
			if header.compressed || header.rate == 0 || channels == 0 || length%channels != 0 {
				return dsdHeader{}, fmt.Errorf("%w: invalid DSDIFF sample geometry", audio.ErrUnsupportedFormat)
			}
			if uint64(length/channels) > math.MaxUint64/8 {
				return dsdHeader{}, fmt.Errorf("%w: DSDIFF sample count overflow", audio.ErrUnsupportedFormat)
			}
			header.data = chunk.start
			header.samples = uint64(length/channels) * 8
			return header, nil
		}
		offset = chunk.next
	}
	return dsdHeader{}, fmt.Errorf("%w: missing DSDIFF sound data", audio.ErrUnsupportedFormat)
}

func readDFFProperties(file io.ReaderAt, prop dffChunk) (dsdHeader, error) {
	var word [4]byte
	if prop.end-prop.start < int64(len(word)) {
		return dsdHeader{}, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(word[:], prop.start); err != nil {
		return dsdHeader{}, err
	}
	if string(word[:]) != "SND " {
		return dsdHeader{}, fmt.Errorf("%w: DSDIFF property type", audio.ErrUnsupportedFormat)
	}
	var header dsdHeader
	var compression bool
	for offset := prop.start + 4; offset < prop.end; {
		chunk, err := readDFFChunk(file, offset, prop.end)
		if err != nil {
			return dsdHeader{}, err
		}
		switch chunk.name {
		case "FS  ", "CMPR":
			if chunk.end-chunk.start < int64(len(word)) {
				return dsdHeader{}, io.ErrUnexpectedEOF
			}
			if _, err := file.ReadAt(word[:], chunk.start); err != nil {
				return dsdHeader{}, err
			}
			if chunk.name == "FS  " {
				rate := binary.BigEndian.Uint32(word[:])
				if !supportedDSDRate(rate) {
					return dsdHeader{}, fmt.Errorf("%w: DSDIFF rate %d", audio.ErrUnsupportedFormat, rate)
				}
				header.rate = int(rate)
			} else {
				switch string(word[:]) {
				case "DSD ":
					header.compressed = false
				case "DST ":
					header.compressed = true
				default:
					return dsdHeader{}, fmt.Errorf("%w: DSDIFF compression %q", audio.ErrUnsupportedFormat, word)
				}
				compression = true
			}
		case "CHNL":
			header.layout, err = readDFFChannels(file, chunk)
			if err != nil {
				return dsdHeader{}, err
			}
		}
		offset = chunk.next
	}
	if !compression {
		return dsdHeader{}, fmt.Errorf("%w: missing DSDIFF compression type", audio.ErrUnsupportedFormat)
	}
	return header, nil
}

func readDFFChannels(file io.ReaderAt, chunk dffChunk) (audio.Layout, error) {
	var data [2 + 4*maxDSDChannels]byte
	if chunk.end-chunk.start < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := file.ReadAt(data[:2], chunk.start); err != nil {
		return nil, err
	}
	count := int(binary.BigEndian.Uint16(data[:2]))
	if count < 1 || count > maxDSDChannels || int64(2+4*count) > chunk.end-chunk.start {
		return nil, fmt.Errorf("%w: invalid DSDIFF channel count %d", audio.ErrUnsupportedFormat, count)
	}
	if _, err := file.ReadAt(data[2:2+4*count], chunk.start+2); err != nil {
		return nil, err
	}
	if count == 1 {
		return audio.MonoLayout, nil
	}
	layout := make(audio.Layout, 0, count)
	for ch := range count {
		id := string(data[2+4*ch : 6+4*ch])
		position := dffSpeaker(id)
		if position == "" || slices.Contains(layout, position) {
			position = audio.Channel(fmt.Sprintf("channel-%d", ch+1))
		}
		layout = append(layout, position)
	}
	return layout, nil
}

func dffSpeaker(id string) audio.Channel {
	switch id {
	case "SLFT", "MLFT":
		return audio.FrontLeft
	case "SRGT", "MRGT":
		return audio.FrontRight
	case "C   ":
		return audio.FrontCenter
	case "LFE ":
		return audio.Subwoofer
	case "LS  ":
		return audio.BackLeft
	case "RS  ":
		return audio.BackRight
	default:
		return ""
	}
}

func supportedDSDRate(rate uint32) bool {
	for _, base := range [...]uint32{44100 * 64, 48000 * 64} {
		if rate%base == 0 {
			multiple := rate / base
			return multiple > 0 && multiple <= 16 && multiple&(multiple-1) == 0
		}
	}
	return false
}

func ceilDSD(n, divisor uint64) uint64 {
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
		chunk, err := readDFFChunk(file, offset, end)
		if err != nil {
			return tagdata.Result{}, err
		}
		if chunk.name == "ID3 " {
			length := chunk.end - chunk.start
			return wire.ReadTags(io.NewSectionReader(file, chunk.start, length), length)
		}
		offset = chunk.next
	}
	return tagdata.Result{}, nil
}

// SampleRate reads the DSD bit rate from a DSF or DSDIFF header.
func SampleRate(file io.ReaderAt, size int64, container string) int {
	header, err := readDSDHeader(file, size, container)
	if err != nil {
		return 0
	}
	return header.rate
}
