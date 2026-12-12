package wave

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/internal/iff"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
)

const (
	sigRIFF              = "RIFF"
	sigRF64              = "RF64"
	sigBW64              = "BW64"
	format               = "WAVE"
	baseFormatSize       = 16
	extensibleFormatSize = 40
	ds64Size             = 28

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
	subformatGUIDSuffix = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
)

// errUnsupported means the file is not WAVE or uses an unsupported encoding.
var errUnsupported = errors.New("unsupported WAVE format")

// errInvalidHeader means a required WAVE header field is absent or malformed.
var errInvalidHeader = media.Corruptf("invalid WAVE header")

// errMetadataLimit means the decoder did not find audio within its metadata budget.
var errMetadataLimit = errors.New("WAVE metadata limit exceeded")

// errNoData means the RIFF chunks end, or turn into zero bytes, before the
// data chunk.
var errNoData = fmt.Errorf("no data chunk: %w", media.ErrNoAudio)

// streamFormat describes the geometry of the WAVE audio data.
type streamFormat struct {
	Tag         uint16
	Channels    int
	SampleRate  int
	Bits        int
	ValidBits   int
	FrameSize   int
	ChannelMask uint32

	Sampler *media.SamplerInfo // From a smpl chunk before the audio.
}

// sniff reports whether header begins with a RIFF, RF64, or BW64 WAVE header.
func sniff(header []byte) bool {
	if len(header) < iff.FileHeaderSize || string(header[8:12]) != format {
		return false
	}
	switch string(header[:4]) {
	case sigRIFF, sigRF64, sigBW64:
		return true
	}
	return false
}

// readStreamHeader walks the RIFF chunks in file order and stops at the data
// payload. The header budget applies to bytes visited before the audio.
func readStreamHeader(r *bufio.Reader, tags *tagdata.Result) (streamFormat, int64, error) {
	var file [iff.FileHeaderSize]byte
	if _, err := io.ReadFull(r, file[:]); err != nil {
		return streamFormat{}, 0, err
	}
	if !sniff(file[:]) {
		return streamFormat{}, 0, errUnsupported
	}
	h := waveHeaderReader{
		r:        r,
		offset:   iff.FileHeaderSize,
		end:      math.MaxInt64,
		extended: string(file[:4]) != sigRIFF,
		sizes:    riffExtendedSizes{data: unknownDataSize},
		tags:     tags,
		tagBytes: iff.MaxTagBytes,
	}
	if size := binary.LittleEndian.Uint32(file[4:]); size != 0 && size != size64 {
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
	sampler  *media.SamplerInfo
}

func (h *waveHeaderReader) read() (streamFormat, int64, error) {
	var chunk [iff.HeaderSize]byte
	for range maxHeaderChunks {
		if h.offset > maxHeaderBytes-iff.HeaderSize {
			break
		}
		if h.offset > h.end-iff.HeaderSize {
			return streamFormat{}, 0, errNoData
		}
		if _, err := io.ReadFull(h.r, chunk[:]); err != nil {
			return streamFormat{}, 0, err
		}
		h.offset += iff.HeaderSize
		id := string(chunk[:4])
		if id == "\x00\x00\x00\x00" {
			// A chunk ID is printable ASCII. Zeros are space reserved for a
			// file that is still being written or copied.
			return streamFormat{}, 0, errNoData
		}
		length := int64(binary.LittleEndian.Uint32(chunk[4:]))
		if length == size64 {
			var err error
			length, err = h.sizes.resolve(id)
			if err != nil {
				return streamFormat{}, 0, err
			}
		}
		if length >= 0 && length > h.end-h.offset {
			return streamFormat{}, 0, errInvalidHeader
		}
		if id == riffData {
			if h.format.Channels == 0 || h.extended && h.sizes.end == 0 {
				return streamFormat{}, 0, errInvalidHeader
			}
			f := h.format
			f.Sampler = h.sampler
			return f, length, nil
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
	return streamFormat{}, 0, errMetadataLimit
}

func (h *waveHeaderReader) readChunk(id string, length int64) error {
	payload := &io.LimitedReader{R: h.r, N: length}
	switch id {
	case "fmt ":
		var data [extensibleFormatSize]byte
		body := data[:min(length, int64(len(data)))]
		if _, err := io.ReadFull(payload, body); err != nil {
			return err
		}
		format, err := decodeWaveFormat(body)
		if err != nil {
			return err
		}
		h.format = format
	case ds64Chunk:
		if h.extended {
			if err := h.sizes.read(payload, length); err != nil {
				return err
			}
			h.end = min(h.end, h.sizes.end)
			if length > h.end-h.offset {
				return errInvalidHeader
			}
		}
	case smplChunk:
		sampler, err := readSmpl(payload, length)
		if err != nil {
			return err
		}
		h.sampler = sampler
	case riffList, tagdata.ID3ChunkName, riffID3Lower:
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
	if len(body) < baseFormatSize {
		return 0, 0, errInvalidHeader
	}
	order := binary.LittleEndian
	tag = order.Uint16(body)
	if tag != extensibleTag {
		return tag, 0, nil
	}
	if len(body) < extensibleFormatSize || order.Uint16(body[16:]) < extensibleFormatSize-18 {
		return 0, 0, errInvalidHeader
	}
	if string(body[26:40]) != subformatGUIDSuffix {
		return 0, 0, errUnsupported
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
		Tag:         tag,
		Channels:    int(order.Uint16(body[2:])),
		SampleRate:  int(rate),
		Bits:        int(order.Uint16(body[14:])),
		FrameSize:   int(order.Uint16(body[12:])),
		ChannelMask: mask,
	}
	if rate == 0 || rate > math.MaxInt32 || f.Channels < 1 || f.Channels > maxChannels {
		return streamFormat{}, errInvalidHeader
	}

	f.ValidBits = f.Bits
	switch tag {
	case pcmTag:
		switch f.Bits {
		case 8, 16, 24, 32:
		default:
			return streamFormat{}, errUnsupported
		}
		if order.Uint16(body) == extensibleTag {
			valid := int(order.Uint16(body[18:]))
			if valid > f.Bits {
				return streamFormat{}, errInvalidHeader
			}
			if valid > 0 {
				f.ValidBits = valid
			}
		}
	case floatTag:
		if f.Bits != 32 && f.Bits != 64 {
			return streamFormat{}, errUnsupported
		}
	case aLawTag, muLawTag:
		if f.Bits != 8 {
			return streamFormat{}, errUnsupported
		}
	default:
		return streamFormat{}, errUnsupported
	}
	if f.FrameSize != f.Channels*(f.Bits/8) {
		return streamFormat{}, fmt.Errorf("%w: WAVE block alignment", errInvalidHeader)
	}
	return f, nil
}
