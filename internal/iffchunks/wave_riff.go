package iffchunks

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/internal/tagdata"
)

// PCMCodecName is the canonical name for uncompressed PCM.
const PCMCodecName = "PCM"

const (
	riffSignature = "RIFF"
	rf64Signature = "RF64"
	bw64Signature = "BW64"
	waveForm      = "WAVE"
	fileHeader    = FileHeaderSize
	chunkHeader   = HeaderSize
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

	// WAVE-format subtype GUIDs use the 16-bit format tag as their low word.
	waveSubFormatGUIDSuffix = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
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

// SampleRateFromFormat returns the sample rate for a recognized WAVE format.
func SampleRateFromFormat(chunk []byte) int {
	tag, _, err := waveFormatTag(chunk)
	if err != nil {
		return 0
	}
	switch tag {
	case pcmTag, floatTag, aLawTag, muLawTag:
		rate := binary.LittleEndian.Uint32(chunk[4:])
		if rate <= math.MaxInt32 {
			return int(rate)
		}
	}
	return 0
}

// readHeader walks the RIFF chunks in file order and stops at the data
// payload. The header budget applies to bytes visited before the audio.
func readHeader(r *bufio.Reader, tags *tagdata.Result) (streamFormat, int64, error) {
	var file [fileHeader]byte
	if _, err := io.ReadFull(r, file[:]); err != nil {
		return streamFormat{}, 0, err
	}
	if !Sniff(file[:]) {
		return streamFormat{}, 0, ErrUnsupported
	}
	h := waveHeaderReader{
		r:        r,
		offset:   fileHeader,
		end:      math.MaxInt64,
		extended: string(file[:4]) != riffSignature,
		sizes:    riffExtendedSizes{data: unknownDataSize},
		tags:     tags,
		tagBytes: MaxTagBytes,
	}
	if size := binary.LittleEndian.Uint32(file[4:]); size != 0 && size != riffSize64 {
		h.end = 8 + int64(size)
	}
	return h.read()
}

type waveHeaderReader struct {
	r        *bufio.Reader
	offset   int64
	end      int64
	extended bool
	sizes    riffExtendedSizes
	format   streamFormat
	tags     *tagdata.Result
	tagBytes int64
}

func (h *waveHeaderReader) read() (streamFormat, int64, error) {
	var chunk [chunkHeader]byte
	for range maxHeaderChunks {
		if h.offset > maxHeaderBytes-chunkHeader {
			break
		}
		if h.offset > h.end-chunkHeader {
			return streamFormat{}, 0, ErrInvalidHeader
		}
		if _, err := io.ReadFull(h.r, chunk[:]); err != nil {
			return streamFormat{}, 0, err
		}
		h.offset += chunkHeader
		id := string(chunk[:4])
		length := int64(binary.LittleEndian.Uint32(chunk[4:]))
		if length == riffSize64 {
			var err error
			length, err = h.sizes.resolve(id)
			if err != nil {
				return streamFormat{}, 0, err
			}
		}
		if length >= 0 && length > h.end-h.offset {
			return streamFormat{}, 0, ErrInvalidHeader
		}
		if id == riffData {
			if h.format.channels == 0 || h.extended && h.sizes.end == 0 {
				return streamFormat{}, 0, ErrInvalidHeader
			}
			return h.format, length, nil
		}
		if length < 0 || length > maxHeaderBytes-h.offset {
			break
		}
		if err := h.readChunk(id, length); err != nil {
			return streamFormat{}, 0, err
		}
		h.offset += length
		if length%2 != 0 {
			if err := h.skipAlignment(); err != nil {
				return streamFormat{}, 0, err
			}
		}
	}
	return streamFormat{}, 0, ErrMetadataLimit
}

func (h *waveHeaderReader) readChunk(id string, length int64) error {
	payload := &io.LimitedReader{R: h.r, N: length}
	switch id {
	case "fmt ":
		var data [fullFormat]byte
		body := data[:min(length, int64(len(data)))]
		if _, err := io.ReadFull(payload, body); err != nil {
			return err
		}
		format, err := decodeWaveFormat(body)
		if err != nil {
			return err
		}
		h.format = format
	case riffDS64:
		if h.extended {
			if err := h.sizes.read(payload, length); err != nil {
				return err
			}
			h.end = min(h.end, h.sizes.end)
			if length > h.end-h.offset {
				return ErrInvalidHeader
			}
		}
	case riffList, riffID3, riffID3Lower:
		if h.tags != nil && Reserve(&h.tagBytes, length) == nil {
			if err := readStreamTags(payload, h.tags, id, length); err != nil {
				return err
			}
		}
	}
	_, err := h.r.Discard(int(payload.N))
	return err
}

func (h *waveHeaderReader) skipAlignment() error {
	// A few existing writers omit the pad. A FourCC already at the
	// current position is enough to continue their header scan.
	next, err := h.r.Peek(4)
	if err != nil {
		return err
	}
	for _, ch := range next {
		if ch < ' ' || ch > '~' {
			if _, err := h.r.ReadByte(); err != nil {
				return err
			}
			h.offset++
			break
		}
	}
	return nil
}

func waveFormatTag(body []byte) (tag uint16, mask uint32, err error) {
	if len(body) < baseFormat {
		return 0, 0, ErrInvalidHeader
	}
	order := binary.LittleEndian
	tag = order.Uint16(body)
	if tag != extensibleTag {
		return tag, 0, nil
	}
	if len(body) < fullFormat || order.Uint16(body[16:]) < fullFormat-18 {
		return 0, 0, ErrInvalidHeader
	}
	if string(body[26:40]) != waveSubFormatGUIDSuffix {
		return 0, 0, ErrUnsupported
	}
	return order.Uint16(body[24:]), order.Uint32(body[20:]), nil
}

func decodeWaveFormat(body []byte) (streamFormat, error) {
	tag, mask, err := waveFormatTag(body)
	if err != nil {
		return streamFormat{}, err
	}
	order := binary.LittleEndian
	rate := order.Uint32(body[4:])
	f := streamFormat{
		tag:         tag,
		channels:    int(order.Uint16(body[2:])),
		sampleRate:  int(rate),
		bits:        int(order.Uint16(body[14:])),
		frameSize:   int(order.Uint16(body[12:])),
		channelMask: mask,
	}
	if rate == 0 || rate > math.MaxInt32 || f.channels < 1 || f.channels > maxChannels {
		return streamFormat{}, ErrInvalidHeader
	}

	f.validBits = f.bits
	switch tag {
	case pcmTag:
		switch f.bits {
		case 8, 16, 24, 32:
		default:
			return streamFormat{}, ErrUnsupported
		}
		if order.Uint16(body) == extensibleTag {
			valid := int(order.Uint16(body[18:]))
			if valid > f.bits {
				return streamFormat{}, ErrInvalidHeader
			}
			if valid > 0 {
				f.validBits = valid
			}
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
		return streamFormat{}, fmt.Errorf("%w: WAVE block alignment", ErrInvalidHeader)
	}
	return f, nil
}
