package truehd

import "encoding/binary"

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
