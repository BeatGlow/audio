// Package xiph holds the pieces of the Vorbis and Opus formats that codecs
// and containers share: Xiph lacing of header packets, the Vorbis I speaker
// order, the Opus table of contents and the OpusHead identification header.
package xiph

import (
	"github.com/BeatGlow/audio/media"
)

// ErrLacing reports Xiph-laced header packets that do not hold the expected
// packet count.
var ErrLacing = media.Corruptf("invalid Xiph-laced headers")

// Lace joins header packets as Matroska stores them in CodecPrivate and as
// the Vorbis RTP and MP4 mappings do: the packet count less one, the lengths
// of all but the last packet in base 255, and the packets. The count must be
// between one and 256.
func Lace(packets [][]byte) []byte {
	if len(packets) == 0 {
		return nil
	}
	out := []byte{byte(len(packets) - 1)}
	for _, p := range packets[:len(packets)-1] {
		n := len(p)
		for ; n >= 255; n -= 255 {
			out = append(out, 255)
		}
		out = append(out, byte(n))
	}
	for _, p := range packets {
		out = append(out, p...)
	}
	return out
}

// Unlace splits Xiph-laced data into exactly count packets, which borrow from
// data. It returns ErrLacing when the data holds another count or a length
// runs past the end.
func Unlace(data []byte, count int) ([][]byte, error) {
	if count < 1 || len(data) == 0 || int(data[0]) != count-1 {
		return nil, ErrLacing
	}
	pos := 1
	lengths := make([]int, count-1)
	for i := range lengths {
		for {
			if pos >= len(data) {
				return nil, ErrLacing
			}
			b := data[pos]
			pos++
			lengths[i] += int(b)
			if b != 255 {
				break
			}
		}
	}
	out := make([][]byte, 0, count)
	for _, n := range lengths {
		if n > len(data)-pos {
			return nil, ErrLacing
		}
		out = append(out, data[pos:pos+n:pos+n])
		pos += n
	}
	return append(out, data[pos:]), nil
}
