package header

import (
	"fmt"
	"io"
)

// SyncframeSize reads the declared size from the six-byte syncframe prefix.
func SyncframeSize(data []byte) (int, error) {
	if len(data) < 6 {
		return 0, io.ErrUnexpectedEOF
	}
	// Obtain the syncframe size before parsing BSI, so a malformed Frame
	// cannot consume fields from the next frame in a concatenated packet.
	if int(data[0])<<8|int(data[1]) != syncWord {
		return 0, fmt.Errorf("%w: no syncword", ErrFormat)
	}
	bsid := int(data[5] >> 3)
	var size int
	switch {
	case bsid <= 8:
		fscod, frmsizecod := int(data[4]>>6), int(data[4]&63)
		if fscod == 3 || frmsizecod >= 2*len(bitrates) {
			return 0, fmt.Errorf("%w: invalid AC-3 frame size code", ErrFormat)
		}
		size = 2 * frameWords(fscod, frmsizecod)
	case bsid == 9 || bsid == 10:
		return 0, fmt.Errorf("%w: AC-3 bsid %d", ErrUnsupported, bsid)
	case bsid <= 16:
		size = 2 * ((int(data[2]&7)<<8 | int(data[3])) + 1)
	default:
		return 0, fmt.Errorf("%w: Dolby bsid %d", ErrFormat, bsid)
	}
	if size < 8 {
		return 0, fmt.Errorf("%w: Dolby syncframe of %d bytes", ErrFormat, size)
	}
	return size, nil
}

// IsEnhanced identifies E-AC-3 syntax in a syncframe prefix.
func IsEnhanced(prefix []byte) bool {
	return len(prefix) >= 6 && prefix[0] == 0x0b && prefix[1] == 0x77 &&
		prefix[5]>>3 >= 11 && prefix[5]>>3 <= 16
}

// IsDependent identifies a dependent E-AC-3 syncframe from its prefix.
func IsDependent(prefix []byte) bool {
	return IsEnhanced(prefix) && int(prefix[2]>>6) == StreamDependent
}

// SyncframeRate validates a complete syncframe and returns its sample rate.
func SyncframeRate(data []byte) (int, error) {
	h, frame, err := ParseSyncframe(data, IsEnhanced(data))
	if err != nil {
		return 0, err
	}
	if err := CheckCRC(frame, h.Enhanced); err != nil {
		return 0, err
	}
	return h.RateHz, nil
}

// ParseSyncframe validates a complete syncframe header and returns its bytes.
func ParseSyncframe(data []byte, enhanced bool) (Frame, []byte, error) {
	var h Frame
	size, err := SyncframeSize(data)
	if err != nil {
		return h, nil, err
	}
	if size > len(data) {
		return h, nil, io.ErrUnexpectedEOF
	}
	frame := data[:size]
	var bits Bits
	bits.Init(frame[:size-2])
	if err := h.parse(&bits); err != nil {
		return h, nil, err
	}
	if h.Enhanced != enhanced {
		return h, nil, fmt.Errorf("%w: Dolby syncframe codec disagrees with the track", ErrFormat)
	}
	if h.Enhanced && h.SubstreamID != 0 {
		return h, nil, fmt.Errorf("%w: E-AC-3 additional substream", ErrUnsupported)
	}
	return h, frame, nil
}

// PrefixSize is the size of the AC-3 and E-AC-3 syncframe prefix.
const PrefixSize = 6

// MaxSyncframeSize follows from the E-AC-3 11-bit word count.
const MaxSyncframeSize = 4096

// MatchPrefix identifies the requested standalone Dolby Digital stream type.
func MatchPrefix(prefix []byte, enhanced bool) bool {
	return len(prefix) >= PrefixSize && prefix[0] == 0x0b && prefix[1] == 0x77 &&
		IsEnhanced(prefix) == enhanced
}

// SampleRate reads the first syncframe and returns its encoded sample rate.
func SampleRate(input io.Reader) int {
	var storage [MaxSyncframeSize]byte
	unit, err := ReadSyncframe(input, storage[:])
	if err != nil {
		return 0
	}
	rate, _ := SyncframeRate(unit)
	return rate
}

// ReadSyncframe reads one complete syncframe into dst.
func ReadSyncframe(input io.Reader, dst []byte) ([]byte, error) {
	if len(dst) < PrefixSize {
		return nil, io.ErrShortBuffer
	}
	if _, err := io.ReadFull(input, dst[:PrefixSize]); err != nil {
		return nil, err
	}
	size, err := SyncframeSize(dst[:PrefixSize])
	if err != nil {
		return nil, err
	}
	if size > len(dst) {
		return nil, io.ErrShortBuffer
	}
	if _, err := io.ReadFull(input, dst[PrefixSize:size]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return dst[:size], nil
}
