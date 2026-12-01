// Package header reads WAVE container headers and tags.
package header

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/codec/iff"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag/id3/wire"
)

// Identifier, ALawIdentifier, and MuLawIdentifier identify WAVE payloads.
const (
	Identifier      = "PCM"
	ALawIdentifier  = "A-law"
	MuLawIdentifier = "mu-law"
)

const (
	RIFF                 = "RIFF"
	RF64                 = "RF64"
	BW64                 = "BW64"
	Format               = "WAVE"
	BaseFormatSize       = 16
	ExtensibleFormatSize = 40
	DS64Size             = 28

	PCMTag        = 1
	FloatTag      = 3
	ALawTag       = 6
	MuLawTag      = 7
	ExtensibleTag = 0xfffe

	MaxChannels     = 32
	maxHeaderBytes  = 64 << 20
	maxHeaderChunks = 65_536
	MaxDataSize     = 1 << 62
	unknownDataSize = -1

	// WAVE-format subtype GUIDs use the 16-bit format tag as their low word.
	SubformatGUIDSuffix = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
)

// ErrUnsupported means the file is not WAVE or uses an unsupported encoding.
var ErrUnsupported = errors.New("unsupported WAVE format")

// ErrInvalidHeader means a required WAVE header field is absent or malformed.
var ErrInvalidHeader = errors.New("invalid WAVE header")

// ErrMetadataLimit means the decoder did not find audio within its metadata budget.
var ErrMetadataLimit = errors.New("WAVE metadata limit exceeded")

// StreamFormat describes the geometry of the WAVE audio data.
type StreamFormat struct {
	Tag         uint16
	Channels    int
	SampleRate  int
	Bits        int
	ValidBits   int
	FrameSize   int
	ChannelMask uint32
}

// Sniff reports whether header begins with a RIFF, RF64, or BW64 WAVE header.
func Sniff(header []byte) bool {
	if len(header) < iff.FileHeaderSize || string(header[8:12]) != Format {
		return false
	}
	switch string(header[:4]) {
	case RIFF, RF64, BW64:
		return true
	}
	return false
}

// Inspect returns the encoded payload name and sample rate from the fmt chunk.
func Inspect(file io.ReaderAt, size int64) (codec string, sampleRateHz int) {
	var bytes [ExtensibleFormatSize]byte
	n := iff.ReadChunk(file, size, "fmt ", binary.LittleEndian, bytes[:])
	chunk := bytes[:n]
	tag, _, err := waveFormatTag(chunk)
	if err != nil {
		return "", 0
	}
	rate := binary.LittleEndian.Uint32(chunk[4:])
	if rate == 0 || rate > math.MaxInt32 {
		return "", 0
	}
	switch tag {
	case PCMTag, FloatTag:
		return Identifier, int(rate)
	case ALawTag:
		return ALawIdentifier, int(rate)
	case MuLawTag:
		return MuLawIdentifier, int(rate)
	}
	return "", 0
}

// ReadStreamHeader walks the RIFF chunks in file order and stops at the data
// payload. The header budget applies to bytes visited before the audio.
func ReadStreamHeader(r *bufio.Reader, tags *tagdata.Result) (StreamFormat, int64, error) {
	var file [iff.FileHeaderSize]byte
	if _, err := io.ReadFull(r, file[:]); err != nil {
		return StreamFormat{}, 0, err
	}
	if !Sniff(file[:]) {
		return StreamFormat{}, 0, ErrUnsupported
	}
	h := waveHeaderReader{
		r:        r,
		offset:   iff.FileHeaderSize,
		end:      math.MaxInt64,
		extended: string(file[:4]) != RIFF,
		sizes:    riffExtendedSizes{data: unknownDataSize},
		tags:     tags,
		tagBytes: iff.MaxTagBytes,
	}
	if size := binary.LittleEndian.Uint32(file[4:]); size != 0 && size != Size64 {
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
	format   StreamFormat
	tags     *tagdata.Result
	tagBytes int64
}

func (h *waveHeaderReader) read() (StreamFormat, int64, error) {
	var chunk [iff.HeaderSize]byte
	for range maxHeaderChunks {
		if h.offset > maxHeaderBytes-iff.HeaderSize {
			break
		}
		if h.offset > h.end-iff.HeaderSize {
			return StreamFormat{}, 0, ErrInvalidHeader
		}
		if _, err := io.ReadFull(h.r, chunk[:]); err != nil {
			return StreamFormat{}, 0, err
		}
		h.offset += iff.HeaderSize
		id := string(chunk[:4])
		length := int64(binary.LittleEndian.Uint32(chunk[4:]))
		if length == Size64 {
			var err error
			length, err = h.sizes.resolve(id)
			if err != nil {
				return StreamFormat{}, 0, err
			}
		}
		if length >= 0 && length > h.end-h.offset {
			return StreamFormat{}, 0, ErrInvalidHeader
		}
		if id == riffData {
			if h.format.Channels == 0 || h.extended && h.sizes.end == 0 {
				return StreamFormat{}, 0, ErrInvalidHeader
			}
			return h.format, length, nil
		}
		if length < 0 || length > maxHeaderBytes-h.offset {
			break
		}
		if err := h.readChunk(id, length); err != nil {
			return StreamFormat{}, 0, err
		}
		h.offset += length
		if length%2 != 0 {
			if err := h.skipAlignment(); err != nil {
				return StreamFormat{}, 0, err
			}
		}
	}
	return StreamFormat{}, 0, ErrMetadataLimit
}

func (h *waveHeaderReader) readChunk(id string, length int64) error {
	payload := &io.LimitedReader{R: h.r, N: length}
	switch id {
	case "fmt ":
		var data [ExtensibleFormatSize]byte
		body := data[:min(length, int64(len(data)))]
		if _, err := io.ReadFull(payload, body); err != nil {
			return err
		}
		format, err := decodeWaveFormat(body)
		if err != nil {
			return err
		}
		h.format = format
	case DS64Chunk:
		if h.extended {
			if err := h.sizes.read(payload, length); err != nil {
				return err
			}
			h.end = min(h.end, h.sizes.end)
			if length > h.end-h.offset {
				return ErrInvalidHeader
			}
		}
	case riffList, wire.ChunkName, riffID3Lower:
		if h.tags != nil && iff.Reserve(&h.tagBytes, length) == nil {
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
	if len(body) < BaseFormatSize {
		return 0, 0, ErrInvalidHeader
	}
	order := binary.LittleEndian
	tag = order.Uint16(body)
	if tag != ExtensibleTag {
		return tag, 0, nil
	}
	if len(body) < ExtensibleFormatSize || order.Uint16(body[16:]) < ExtensibleFormatSize-18 {
		return 0, 0, ErrInvalidHeader
	}
	if string(body[26:40]) != SubformatGUIDSuffix {
		return 0, 0, ErrUnsupported
	}
	return order.Uint16(body[24:]), order.Uint32(body[20:]), nil
}

func decodeWaveFormat(body []byte) (StreamFormat, error) {
	tag, mask, err := waveFormatTag(body)
	if err != nil {
		return StreamFormat{}, err
	}
	order := binary.LittleEndian
	rate := order.Uint32(body[4:])
	f := StreamFormat{
		Tag:         tag,
		Channels:    int(order.Uint16(body[2:])),
		SampleRate:  int(rate),
		Bits:        int(order.Uint16(body[14:])),
		FrameSize:   int(order.Uint16(body[12:])),
		ChannelMask: mask,
	}
	if rate == 0 || rate > math.MaxInt32 || f.Channels < 1 || f.Channels > MaxChannels {
		return StreamFormat{}, ErrInvalidHeader
	}

	f.ValidBits = f.Bits
	switch tag {
	case PCMTag:
		switch f.Bits {
		case 8, 16, 24, 32:
		default:
			return StreamFormat{}, ErrUnsupported
		}
		if order.Uint16(body) == ExtensibleTag {
			valid := int(order.Uint16(body[18:]))
			if valid > f.Bits {
				return StreamFormat{}, ErrInvalidHeader
			}
			if valid > 0 {
				f.ValidBits = valid
			}
		}
	case FloatTag:
		if f.Bits != 32 && f.Bits != 64 {
			return StreamFormat{}, ErrUnsupported
		}
	case ALawTag, MuLawTag:
		if f.Bits != 8 {
			return StreamFormat{}, ErrUnsupported
		}
	default:
		return StreamFormat{}, ErrUnsupported
	}
	if f.FrameSize != f.Channels*(f.Bits/8) {
		return StreamFormat{}, fmt.Errorf("%w: WAVE block alignment", ErrInvalidHeader)
	}
	return f, nil
}
