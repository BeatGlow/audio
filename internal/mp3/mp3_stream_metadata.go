package mp3

import (
	"bytes"
	"encoding/binary"

	"github.com/BeatGlow/audio/internal/tagdata"
)

const id3v1Size = 128

// trailerPrefixSize reports the next metadata block or padding run at a
// confirmed audio boundary. Tag lengths may exceed the current read window.
func trailerPrefixSize(input []byte) int {
	if len(input) == 0 {
		return 0
	}
	switch input[0] {
	case 0:
		size := len(input) - len(bytes.TrimLeft(input, "\x00"))
		if size >= HeaderSize || size == len(input) {
			return size
		}
		if IsLayerIIIHeader(input[size:]) {
			return size
		}
	case 'T':
		if len(input) >= id3v1Size && string(input[:3]) == "TAG" {
			return id3v1Size
		}
	case 'I':
		if size, ok := tagdata.ID3TagSize(input); ok {
			return int(size)
		}
	case 'A':
		return apeTrailerSize(input)
	case 'L':
		if bytes.HasPrefix(input, []byte("LYRICSBEGIN")) {
			return len(input)
		}
	}
	return 0
}

func apeTrailerSize(input []byte) int {
	const preambleSize = 32
	if len(input) < preambleSize || string(input[:8]) != "APETAGEX" {
		return 0
	}
	version := binary.LittleEndian.Uint32(input[8:12])
	tagSize := int64(binary.LittleEndian.Uint32(input[12:16]))
	if (version != 1000 && version != 2000) || tagSize < preambleSize || tagSize > 16<<20 {
		return 0
	}
	if binary.LittleEndian.Uint32(input[20:24])&(1<<29) == 0 {
		return preambleSize
	}
	return preambleSize + int(tagSize)
}

// xingTag holds the fields of an Xing or Info tag. The layout is the public
// Xing VBR header description: the tag id, 4 bytes of big-endian flags, then
// in order the frame count (flag 1), the byte count (flag 2), a 100-byte seek
// table (flag 4) and a quality value (flag 8).
type xingTag struct {
	Frames    uint32
	HasFrames bool
	Bytes     uint32 // Size of the stream counted from the tag frame.
	HasBytes  bool
	// TOC entry i is the byte position of i percent of the duration, as a
	// fraction of Bytes over 256.
	TOC        [100]byte
	HasTOC     bool
	LAMEOffset int // Where the LAME extension begins in the frame.
}

// Xing and Info tags follow the header, optional CRC and side information.
func parseXingTag(frame []byte, sampleRate, channels int) (tag xingTag, ok bool) {
	if len(frame) < HeaderSize {
		return tag, false
	}
	offset := HeaderSize + sideInfoSize(sampleRate, channels)
	if frame[1]&1 == 0 {
		offset += 2
	}
	if len(frame)-offset < 8 {
		return tag, false
	}
	switch string(frame[offset : offset+4]) {
	case "Xing", "Info":
	default:
		return tag, false
	}
	flags := binary.BigEndian.Uint32(frame[offset+4:])
	offset += 8
	if flags&1 != 0 {
		if len(frame)-offset < 4 {
			return tag, false
		}
		tag.Frames, tag.HasFrames = binary.BigEndian.Uint32(frame[offset:]), true
		offset += 4
	}
	if flags&2 != 0 {
		if len(frame)-offset < 4 {
			return tag, false
		}
		tag.Bytes, tag.HasBytes = binary.BigEndian.Uint32(frame[offset:]), true
		offset += 4
	}
	if flags&4 != 0 {
		if len(frame)-offset < len(tag.TOC) {
			return tag, false
		}
		copy(tag.TOC[:], frame[offset:])
		tag.HasTOC = true
		offset += len(tag.TOC)
	}
	if flags&8 != 0 {
		offset += 4 // quality
	}
	if offset > len(frame) {
		return tag, false
	}
	tag.LAMEOffset = offset
	return tag, true
}

// Only the audio frame count and position of the LAME extension are needed.
func parseXing(frame []byte, sampleRate, channels int) (frames uint32, lameOffset int, ok bool) {
	tag, ok := parseXingTag(frame, sampleRate, channels)
	return tag.Frames, tag.LAMEOffset, ok
}

func sideInfoSize(sampleRate, channels int) int {
	switch {
	case sampleRate >= 32_000 && channels == 2:
		return 32
	case sampleRate < 32_000 && channels == 1:
		return 9
	default:
		return 17
	}
}

func parseLAME(frame []byte, offset int) (delay, padding int, ok bool) {
	const delayOffset = 21
	if len(frame)-offset < delayOffset+3 {
		return 0, 0, false
	}
	switch string(frame[offset : offset+4]) {
	case "LAME", "Lavc", "Lavf", "WaxF":
	default:
		return 0, 0, false
	}
	p := offset + delayOffset
	delay = int(frame[p])<<4 | int(frame[p+1])>>4
	padding = int(frame[p+1]&0x0f)<<8 | int(frame[p+2])
	return delay, padding, true
}

// vbriTag holds the fields of a Fraunhofer VBRI tag, which sits at offset 36
// of its frame: "VBRI", version (2 bytes), delay (2), quality (2), byte count
// (4) and frame count (4), all big-endian.
type vbriTag struct {
	Bytes  uint32 // Size of the stream counted from the tag frame.
	Frames uint32
}

func parseVBRITag(frame []byte) (tag vbriTag, ok bool) {
	const offset = HeaderSize + 32
	if len(frame) < offset+26 || string(frame[offset:offset+4]) != "VBRI" {
		return tag, false
	}
	return vbriTag{
		Bytes:  binary.BigEndian.Uint32(frame[offset+10:]),
		Frames: binary.BigEndian.Uint32(frame[offset+14:]),
	}, true
}

func parseVBRI(frame []byte) (frames uint32, ok bool) {
	tag, ok := parseVBRITag(frame)
	return tag.Frames, ok
}
