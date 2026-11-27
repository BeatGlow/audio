package wave

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// The RIFF/fmt/ds64 reader is adapted from go-wav's internal/riff package.

const (
	riffSignature = "RIFF"
	rf64Signature = "RF64"
	bw64Signature = "BW64"
	waveForm      = "WAVE"
	fileHeader    = 12
	chunkHeader   = 8
	baseFormat    = 16
	fullFormat    = 40
	ds64Size      = 28

	pcmTag        = 1
	floatTag      = 3
	aLawTag       = 6
	muLawTag      = 7
	extensibleTag = 0xfffe

	maxChannels     = 32
	maxHeaderBytes  = 64 << 20
	maxHeaderChunks = 65_536
	maxDataSize     = 1 << 62
	unknownDataSize = -1
)

// ErrUnsupported means the file is not WAVE or uses an unsupported encoding.
var ErrUnsupported = errors.New("unsupported WAVE format")

// ErrInvalidHeader means a required WAVE header field is absent or malformed.
var ErrInvalidHeader = errors.New("invalid WAVE header")

// ErrMetadataLimit means the decoder did not find audio within its metadata budget.
var ErrMetadataLimit = errors.New("WAVE metadata limit exceeded")

type streamFormat struct {
	tag         uint16
	channels    int
	sampleRate  int
	bits        int
	validBits   int
	frameSize   int
	channelMask uint32
}

// Sniff reports whether header begins with a RIFF, RF64, or BW64 WAVE header.
func Sniff(header []byte) bool {
	if len(header) < fileHeader || string(header[8:12]) != waveForm {
		return false
	}
	switch string(header[:4]) {
	case riffSignature, rf64Signature, bw64Signature:
		return true
	}
	return false
}

// SampleRateFromFormat returns the sample rate for a recognized WAVE format
// tag. Metadata probing does not apply the limits used to allocate PCM buffers.
func SampleRateFromFormat(chunk []byte) int {
	if len(chunk) < baseFormat {
		return 0
	}
	tag, _, err := formatTag(chunk[:min(len(chunk), fullFormat)])
	if err != nil {
		return 0
	}
	switch tag {
	case pcmTag, floatTag, aLawTag, muLawTag:
		rate := binary.LittleEndian.Uint32(chunk[4:8])
		if rate <= math.MaxInt32 {
			return int(rate)
		}
	}
	return 0
}

// readHeader stops at the first byte of audio. It never seeks, or allocates
// memory according to a chunk size from the file.
func readHeader(r *bufio.Reader, tags *tagdata.Result) (streamFormat, int64, error) {
	var file [fileHeader]byte
	if _, err := io.ReadFull(r, file[:]); err != nil {
		return streamFormat{}, 0, err
	}
	if !Sniff(file[:]) {
		return streamFormat{}, 0, ErrUnsupported
	}
	sized64 := string(file[:4]) != riffSignature

	var format streamFormat
	var dataSize64 uint64
	var haveDS64 bool
	remaining := int64(maxHeaderBytes - fileHeader)
	tagBytes := int64(iffchunks.MaxTagBytes)
	var header [chunkHeader]byte
	var payload [fullFormat]byte
	for range maxHeaderChunks {
		if remaining < chunkHeader {
			break
		}
		remaining -= chunkHeader
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return streamFormat{}, 0, err
		}
		size := int64(binary.LittleEndian.Uint32(header[4:]))
		id := string(header[:4])
		if id == "data" {
			if format.channels == 0 || (sized64 && !haveDS64) {
				return streamFormat{}, 0, ErrInvalidHeader
			}
			dataSize, err := audioSize(size, sized64, dataSize64)
			return format, dataSize, err
		}
		if size > remaining {
			break
		}
		remaining -= size
		oddSize := size%2 != 0
		switch id {
		case "fmt ":
			if size < baseFormat {
				return streamFormat{}, 0, ErrInvalidHeader
			}
			n := min(size, fullFormat)
			if _, err := io.ReadFull(r, payload[:n]); err != nil {
				return streamFormat{}, 0, err
			}
			var err error
			format, err = parseFormat(payload[:n])
			if err != nil {
				return streamFormat{}, 0, err
			}
			size -= n
		case "ds64":
			if size < ds64Size {
				return streamFormat{}, 0, ErrInvalidHeader
			}
			if _, err := io.ReadFull(r, payload[:ds64Size]); err != nil {
				return streamFormat{}, 0, err
			}
			dataSize64 = binary.LittleEndian.Uint64(payload[8:16])
			haveDS64 = true
			size -= ds64Size
		case riffList, riffID3, riffID3Lower:
			if tags != nil && iffchunks.Reserve(&tagBytes, size) == nil {
				if err := readStreamTags(r, tags, id, size); err != nil {
					return streamFormat{}, 0, err
				}
				size = 0
			}
		}
		if _, err := r.Discard(int(size)); err != nil {
			return streamFormat{}, 0, err
		}
		if oddSize {
			remaining--
			if err := skipPad(r); err != nil {
				return streamFormat{}, 0, err
			}
		}
	}
	return streamFormat{}, 0, ErrMetadataLimit
}

func audioSize(size int64, sized64 bool, dataSize64 uint64) (int64, error) {
	if sized64 {
		if dataSize64 > maxDataSize {
			return 0, fmt.Errorf("%w: data chunk is too large", ErrInvalidHeader)
		}
		return int64(dataSize64), nil
	}
	if size == math.MaxUint32 {
		return unknownDataSize, nil
	}
	return size, nil
}

// skipPad also accepts writers that omit the pad byte before a FourCC.
func skipPad(r *bufio.Reader) error {
	next, err := r.Peek(4)
	if err != nil {
		return err
	}
	for _, c := range next {
		if c < 0x20 || c > 0x7e {
			_, err := r.Discard(1)
			return err
		}
	}
	return nil
}

func formatTag(b []byte) (uint16, uint32, error) {
	tag := binary.LittleEndian.Uint16(b[:2])
	if tag != extensibleTag {
		return tag, 0, nil
	}
	if len(b) != fullFormat || binary.LittleEndian.Uint16(b[16:18]) < 22 {
		return 0, 0, ErrInvalidHeader
	}
	// The supported SubFormat GUIDs differ in the first two bytes.
	const guidSuffix = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
	if string(b[26:40]) != guidSuffix {
		return 0, 0, ErrUnsupported
	}
	return binary.LittleEndian.Uint16(b[24:26]), binary.LittleEndian.Uint32(b[20:24]), nil
}

func parseFormat(b []byte) (streamFormat, error) {
	rate := binary.LittleEndian.Uint32(b[4:8])
	tag, mask, err := formatTag(b)
	if err != nil {
		return streamFormat{}, err
	}
	f := streamFormat{
		tag:         tag,
		channelMask: mask,
		channels:    int(binary.LittleEndian.Uint16(b[2:4])),
		bits:        int(binary.LittleEndian.Uint16(b[14:16])),
		frameSize:   int(binary.LittleEndian.Uint16(b[12:14])),
	}
	if rate == 0 || rate > math.MaxInt32 || f.channels < 1 || f.channels > maxChannels {
		return streamFormat{}, ErrInvalidHeader
	}
	f.sampleRate = int(rate)
	switch f.tag {
	case pcmTag:
		f.validBits = f.bits
		if binary.LittleEndian.Uint16(b[:2]) == extensibleTag {
			if valid := int(binary.LittleEndian.Uint16(b[18:20])); valid != 0 {
				if valid > f.bits {
					return streamFormat{}, ErrInvalidHeader
				}
				f.validBits = valid
			}
		}
		switch f.bits {
		case 8, 16, 24, 32:
		default:
			return streamFormat{}, ErrUnsupported
		}
	case floatTag:
		if f.bits != 32 && f.bits != 64 {
			return streamFormat{}, ErrUnsupported
		}
	case aLawTag, muLawTag:
		if f.bits != 8 {
			return streamFormat{}, ErrUnsupported
		}
	default:
		return streamFormat{}, ErrUnsupported
	}
	if f.frameSize != f.channels*(f.bits/8) {
		return streamFormat{}, ErrInvalidHeader
	}
	return f, nil
}
