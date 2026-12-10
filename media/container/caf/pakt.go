package caf

import (
	"encoding/binary"
	"fmt"

	"github.com/BeatGlow/audio"
)

const paktHeaderSize = 24

// packetTable is a decoded pakt chunk. offsets and frames are set only when
// the packets differ in size or in frame count.
type packetTable struct {
	packets   int64 // Declared packets.
	valid     int64 // Frames to present.
	priming   int32 // Frames to drop at the start.
	remainder int32 // Frames to drop from the last packet.
	offsets   []int64
	frames    []int64
}

// parsePakt reads a pakt chunk. Its entries are variable-length quantities,
// seven bits per byte with the high bit set on every byte but the last: the
// size in bytes when packets differ in size, and after each size the frames
// when packets differ in length. A table cut short keeps the packets it
// still holds.
func parsePakt(b []byte, d desc) (packetTable, error) {
	if len(b) < paktHeaderSize {
		return packetTable{}, fmt.Errorf("%w: packet table of %d bytes", audio.ErrFormat, len(b))
	}
	o := binary.BigEndian
	t := packetTable{
		packets:   int64(o.Uint64(b)),
		valid:     int64(o.Uint64(b[8:])),
		priming:   int32(o.Uint32(b[16:])),
		remainder: int32(o.Uint32(b[20:])),
	}
	sizes, lengths := d.bytesPerPacket == 0, d.framesPerPacket == 0
	if t.packets < 0 {
		return packetTable{}, fmt.Errorf("%w: %d packets in the packet table", audio.ErrFormat, t.packets)
	}
	if !sizes && !lengths {
		return t, nil
	}
	body := b[paktHeaderSize:]
	// Each packet takes at least one byte.
	n := min(t.packets, int64(len(body)))
	t.offsets = make([]int64, 1, n+1)
	if lengths {
		t.frames = make([]int64, 1, n+1)
	}
	next := func() (int64, bool) {
		var v uint64
		for i := range 9 {
			if i >= len(body) {
				return 0, false
			}
			c := body[i]
			v = v<<7 | uint64(c&0x7f)
			if c&0x80 == 0 {
				body = body[i+1:]
				return int64(v), true
			}
		}
		return 0, false
	}
	for range n {
		size := int64(d.bytesPerPacket)
		var ok bool
		if sizes {
			if size, ok = next(); !ok {
				break
			}
		}
		if lengths {
			frames, ok := next()
			if !ok {
				break
			}
			t.frames = append(t.frames, t.frames[len(t.frames)-1]+frames)
		}
		t.offsets = append(t.offsets, t.offsets[len(t.offsets)-1]+size)
	}
	return t, nil
}

// appendVLQ appends v as a variable-length quantity.
func appendVLQ(dst []byte, v uint64) []byte {
	var tmp [10]byte
	i := len(tmp) - 1
	tmp[i] = byte(v & 0x7f)
	for v >>= 7; v != 0; v >>= 7 {
		i--
		tmp[i] = byte(v&0x7f) | 0x80
	}
	return append(dst, tmp[i:]...)
}
