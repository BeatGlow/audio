package box

import (
	"encoding/binary"
	"fmt"
)

// ParseDOps converts a big-endian Opus decoder configuration into OpusHead.
func ParseDOps(data []byte) ([]byte, error) {
	if len(data) < 11 || data[0] != 0 || data[1] == 0 {
		return nil, fmt.Errorf("dOps: invalid version or channel count: %w", errParse)
	}
	size := 11
	if data[10] != 0 {
		size += 2 + int(data[1])
	}
	if len(data) < size {
		return nil, fmt.Errorf("dOps: truncated channel mapping: %w", errParse)
	}
	head := append([]byte("OpusHead"), data[:size]...)
	head[8] = 1
	binary.LittleEndian.PutUint16(head[10:12], binary.BigEndian.Uint16(data[2:4]))
	binary.LittleEndian.PutUint32(head[12:16], binary.BigEndian.Uint32(data[4:8]))
	binary.LittleEndian.PutUint16(head[16:18], binary.BigEndian.Uint16(data[8:10]))
	return head, nil
}
