package header

import (
	"encoding/binary"
	"io"
)

// TimestampSync identifies a timestamp before a TrueHD access unit.
const TimestampSync = 0x0110

const (
	timestampSize  = 16
	streamSyncSize = 8
	// StreamPrefixSize covers the optional timestamp and major sync word.
	StreamPrefixSize = timestampSize + streamSyncSize
)

// StreamOffset finds the first access unit in a standalone TrueHD prefix.
func StreamOffset(prefix []byte) (int, bool) {
	if len(prefix) >= streamSyncSize && binary.BigEndian.Uint32(prefix[4:8]) == majorSyncFBA {
		return 0, true
	}
	if len(prefix) >= StreamPrefixSize && binary.BigEndian.Uint16(prefix) == TimestampSync &&
		binary.BigEndian.Uint32(prefix[20:24]) == majorSyncFBA {
		return timestampSize, true
	}
	return 0, false
}

// MatchPrefix reports whether prefix is the start of a standalone TrueHD stream.
func MatchPrefix(prefix []byte) bool {
	_, ok := StreamOffset(prefix)
	return ok
}

// Identifier is the registered TrueHD codec name.
const Identifier = "TrueHD"

// SampleRate reads the first access unit, beginning after any timestamp.
func SampleRate(input io.Reader) int {
	var storage [MaxAccessUnitSize]byte
	unit, err := ReadUnit(input, storage[:])
	if err != nil {
		return 0
	}
	var parser Parser
	parsed, err := parser.Parse(unit)
	if err != nil {
		return 0
	}
	return parsed.Format.SampleRate
}

// ReadUnit reads one complete TrueHD access unit into dst.
func ReadUnit(input io.Reader, dst []byte) ([]byte, error) {
	const prefixSize = 2
	if len(dst) < prefixSize {
		return nil, io.ErrShortBuffer
	}
	if _, err := io.ReadFull(input, dst[:prefixSize]); err != nil {
		return nil, err
	}
	size, err := AccessUnitSize(dst[:prefixSize])
	if err != nil {
		return nil, err
	}
	if size > len(dst) {
		return nil, io.ErrShortBuffer
	}
	if _, err := io.ReadFull(input, dst[prefixSize:size]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return dst[:size], nil
}
