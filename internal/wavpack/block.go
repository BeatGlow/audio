// Package wavpack decodes WavPack audio.
//
// It handles PCM with hybrid correction and DSD in raw and compressed form.
package wavpack

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio/media"
)

// HeaderSize is the size of the fixed block header.
const HeaderSize = 32

const (
	apeTagSignature  = "APETAGEX"
	id3v1Signature   = "TAG"
	wavPackSignature = "wvpk"
)

const (
	wvChecksum      = 1 << 28
	wvCross         = 1 << 5
	wvDSD           = 1 << 31
	wvEnd           = 1 << 12
	wvExtended      = 1 << 8
	wvFalseStereo   = 1 << 30
	wvFloat         = 1 << 7
	wvHybrid        = 1 << 3
	wvHybridBalance = 1 << 10
	wvHybridBitrate = 1 << 9
	wvJoint         = 1 << 4
	wvModernShaping = 1 << 29
	wvMono          = 1 << 2
	wvNoiseShaping  = 1 << 6
	wvStart         = 1 << 11
)

// wvMetaIDs is one more than the largest metadata ID that a block keeps.
const wvMetaIDs = 0x30

const (
	wvBlockCRC    = 0x2f
	wvChannels    = 0x0d
	wvCorrection  = 0x0b
	wvCustomRate  = 0x27
	wvDSDData     = 0x0e
	wvExtra       = 0x0c
	wvFloatInfo   = 0x08
	wvHistory     = 0x04
	wvIdentities  = 0x2b
	wvIntegerInfo = 0x09
	wvMedians     = 0x05
	wvNewExtra    = 0x2c
	wvProfile     = 0x06
	wvResidual    = 0x0a
	wvShaping     = 0x07
	wvTerms       = 0x02
	wvWeights     = 0x03
)

const (
	wavPackMaxBlock    = (1 << 20) + 8
	wavPackMaxDSDBlock = 16 << 20
	wavPackMaxFrames   = 3<<16 - 1
)

var (
	errWavPackBlock = media.Corruptf("invalid WavPack block")
	wavPackRates    = [...]int{6000, 8000, 9600, 11025, 12000, 16000, 22050, 24000,
		32000, 44100, 48000, 64000, 88200, 96000, 192000, 0}
)

func wavPackInvalid(message string) error { return fmt.Errorf("%w: %s", errWavPackBlock, message) }

type wavPackHeader struct {
	version  uint16
	size     int
	first    int64
	total    int64
	frames   int
	flags    uint32
	checksum uint32
}

// IsPCM reports whether a prefix is the header of a PCM block of a supported
// version.
func IsPCM(prefix []byte) bool {
	if len(prefix) < HeaderSize || string(prefix[:4]) != wavPackSignature ||
		binary.LittleEndian.Uint32(prefix[24:])&wvDSD != 0 {
		return false
	}
	_, err := parseWavPackHeader(prefix)
	return err == nil
}

// IsDSD reports whether a prefix is a WavPack DSD block.
func IsDSD(prefix []byte) bool {
	return len(prefix) >= HeaderSize && string(prefix[:4]) == wavPackSignature &&
		binary.LittleEndian.Uint32(prefix[24:])&wvDSD != 0
}

func parseWavPackHeader(raw []byte) (wavPackHeader, error) {
	if len(raw) < HeaderSize || string(raw[:4]) != wavPackSignature {
		return wavPackHeader{}, wavPackInvalid("invalid block signature")
	}
	h := wavPackHeader{
		version:  binary.LittleEndian.Uint16(raw[8:]),
		first:    int64(binary.LittleEndian.Uint32(raw[16:])) | int64(raw[10])<<32,
		total:    -1,
		flags:    binary.LittleEndian.Uint32(raw[24:]),
		checksum: binary.LittleEndian.Uint32(raw[28:]),
	}
	size := uint64(binary.LittleEndian.Uint32(raw[4:])) + 8
	frames := binary.LittleEndian.Uint32(raw[20:])
	if size < HeaderSize || uint64(frames) > uint64(math.MaxInt) ||
		h.flags&wvDSD != 0 && size > wavPackMaxDSDBlock ||
		h.flags&wvDSD == 0 && (size > wavPackMaxBlock || size%2 != 0 ||
			frames > wavPackMaxFrames || h.version < 0x402 || h.version > 0x410) {
		return wavPackHeader{}, wavPackInvalid("unsupported block size, sample count, or version")
	}
	h.size, h.frames = int(size), int(frames)
	if total := binary.LittleEndian.Uint32(raw[12:]); total != math.MaxUint32 {
		h.total = int64(total) + int64(raw[11])*(1<<32-1)
	}
	return h, nil
}

func (h wavPackHeader) outputChannels() int {
	if h.flags&wvMono != 0 {
		return 1
	}
	return 2
}

func (h wavPackHeader) codedChannels() int {
	if h.flags&(wvMono|wvFalseStereo) != 0 {
		return 1
	}
	return 2
}

func (h wavPackHeader) validBits() int {
	return (int(h.flags&3)+1)*8 - int(h.flags>>13&31)
}

type wavPackBlock struct {
	wavPackHeader
	raw  []byte            // The whole block, header included.
	meta [wvMetaIDs][]byte // Indexed by metadata ID.
}

func wavPackMetaHeader(raw []byte) (id byte, padded, length int, err error) {
	if len(raw) < 2 || raw[0]&0x80 != 0 && len(raw) < 4 {
		return 0, 0, 0, io.ErrUnexpectedEOF
	}
	id = raw[0]
	padded = int(raw[1]) * 2
	if id&0x80 != 0 {
		padded += int(binary.LittleEndian.Uint16(raw[2:])) << 9
	}
	length = padded - int(id>>6&1)
	if length < 0 {
		return 0, 0, 0, wavPackInvalid("invalid metadata length")
	}
	return id & 0x3f, padded, length, nil
}

// readWavPackHeader reads a block header. A trailing APE or ID3v1 tag reads
// as io.EOF.
func readWavPackHeader(input io.Reader) ([HeaderSize]byte, wavPackHeader, error) {
	var raw [HeaderSize]byte
	n, err := io.ReadFull(input, raw[:])
	if n >= 3 && (string(raw[:3]) == id3v1Signature || n >= 8 && string(raw[:8]) == apeTagSignature) {
		return raw, wavPackHeader{}, io.EOF
	}
	if err != nil {
		return raw, wavPackHeader{}, err
	}
	h, err := parseWavPackHeader(raw[:])
	return raw, h, err
}

func readWavPackBlock(input io.Reader) (wavPackBlock, error) {
	raw, h, err := readWavPackHeader(input)
	if err != nil {
		return wavPackBlock{}, err
	}
	buf := make([]byte, h.size)
	copy(buf, raw[:])
	if _, err := io.ReadFull(input, buf[HeaderSize:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return wavPackBlock{}, err
	}
	return parseWavPackBlock(h, buf)
}

// appendWavPackBlock reads a block and appends it to dst. The block is not
// parsed: Decode checks its metadata and checksum. On error, dst is returned
// unchanged.
func appendWavPackBlock(input io.Reader, dst []byte) ([]byte, wavPackHeader, error) {
	raw, h, err := readWavPackHeader(input)
	if err != nil {
		return dst, wavPackHeader{}, err
	}
	at := len(dst)
	dst = slices.Grow(dst, h.size)[:at+h.size]
	copy(dst[at:], raw[:])
	if _, err := io.ReadFull(input, dst[at+HeaderSize:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return dst[:at], wavPackHeader{}, err
	}
	return dst, h, nil
}

// wavPackHasResidual walks the metadata framing of a whole block and reports
// whether it holds a main residual bitstream, which a correction block does
// not.
func wavPackHasResidual(block []byte) (bool, error) {
	residual := false
	for payload := block[HeaderSize:]; len(payload) != 0; {
		id, padded, _, err := wavPackMetaHeader(payload)
		if err != nil {
			return false, err
		}
		headerSize := 2
		if payload[0]&0x80 != 0 {
			headerSize = 4
		}
		if padded > len(payload)-headerSize {
			return false, wavPackInvalid("metadata extends beyond block")
		}
		residual = residual || id == wvResidual
		payload = payload[headerSize+padded:]
	}
	return residual, nil
}

// skipWavPackBlock reads a block header and skips the payload.
func skipWavPackBlock(input io.Reader) (wavPackHeader, error) {
	_, h, err := readWavPackHeader(input)
	if err != nil {
		return wavPackHeader{}, err
	}
	n := int64(h.size - HeaderSize)
	if seeker, ok := input.(io.Seeker); ok {
		_, err = seeker.Seek(n, io.SeekCurrent)
	} else {
		var copied int64
		copied, err = io.CopyN(io.Discard, input, n)
		if err == io.EOF && copied < n {
			err = io.ErrUnexpectedEOF
		}
	}
	return h, err
}

// parseWavPackBlock reads the metadata of the block in buf, which holds
// exactly h.size bytes. The block keeps buf.
func parseWavPackBlock(h wavPackHeader, buf []byte) (wavPackBlock, error) {
	raw, payload := buf[:HeaderSize], buf[HeaderSize:]
	block := wavPackBlock{wavPackHeader: h, raw: buf}
	for offset := 0; offset < len(payload); {
		record := payload[offset:]
		id, padded, length, err := wavPackMetaHeader(record)
		if err != nil {
			return wavPackBlock{}, err
		}
		headerSize := 2
		if record[0]&0x80 != 0 {
			headerSize = 4
		}
		if padded > len(record)-headerSize {
			return wavPackBlock{}, wavPackInvalid("metadata extends beyond block")
		}
		data := record[headerSize : headerSize+length]
		if h.flags&wvDSD != 0 {
			switch id {
			case wvChannels, wvCustomRate, wvDSDData:
				block.meta[id] = data
			}
			offset += headerSize + padded
			continue
		}
		switch id {
		case wvBlockCRC:
			if block.meta[id] != nil || headerSize != 2 || length != 2 && length != 4 ||
				!wavPackCheckBlock(raw, payload[:offset], data) {
				return wavPackBlock{}, wavPackInvalid("block checksum mismatch")
			}
			block.meta[id] = data
		case wvChannels, wvCorrection, wvCustomRate, wvExtra, wvFloatInfo, wvHistory, wvIdentities,
			wvIntegerInfo, wvMedians, wvNewExtra, wvProfile, wvResidual,
			wvShaping, wvTerms, wvWeights:
			if block.meta[id] != nil {
				return wavPackBlock{}, wavPackInvalid("duplicate block metadata")
			}
			block.meta[id] = data
		default:
			if id != 0 && id&0x20 == 0 {
				return wavPackBlock{}, wavPackInvalid("unknown required block metadata")
			}
		}
		offset += headerSize + padded
	}
	if block.flags&wvDSD == 0 && block.flags&wvChecksum != 0 && block.meta[wvBlockCRC] == nil {
		return wavPackBlock{}, wavPackInvalid("missing block checksum")
	}
	return block, nil
}

func wavPackCheckBlock(header, payload, expected []byte) bool {
	crc := uint32(math.MaxUint32)
	for _, data := range [2][]byte{header, payload} {
		for at := 0; at < len(data); at += 2 {
			crc = 3*crc + uint32(binary.LittleEndian.Uint16(data[at:]))
		}
	}
	if len(expected) == 2 {
		return uint16(crc^(crc>>16)) == binary.LittleEndian.Uint16(expected)
	}
	return crc == binary.LittleEndian.Uint32(expected)
}

func wavPackRate(data []byte) int {
	if len(data) != 3 && len(data) != 4 {
		return 0
	}
	rate := int(data[0]) | int(data[1])<<8 | int(data[2])<<16
	if len(data) == 4 {
		rate |= int(data[3]&0x7f) << 24
	}
	return rate
}
func wavPackChannelFields(data []byte) (channels, streams int, mask uint32) {
	channels = int(data[0])
	maskData := data[1:]
	if len(data) >= 6 {
		channels = (int(data[0]) | int(data[2]&15)<<8) + 1
		streams = (int(data[1]) | int(data[2]>>4)<<8) + 1
		maskData = data[3:]
	}
	for i, value := range maskData {
		mask |= uint32(value) << (8 * i)
	}
	return channels, streams, mask
}
