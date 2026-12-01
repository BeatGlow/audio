package mp3

import (
	"errors"
	"io"
)

// ID3Signature identifies a leading ID3v2 tag.
const ID3Signature = "ID3"

// ID3HeaderSize is the length of an ID3v2 header.
const ID3HeaderSize = 10

// CodecName is the canonical name for MPEG Audio Layer III.
const CodecName = "MP3"

// ID3v2Size reports the bytes occupied by an ID3v2 tag, including its header
// and any ID3v2.4 footer.
func ID3v2Size(header []byte) (size int64, ok bool) {
	if len(header) < ID3HeaderSize || string(header[:len(ID3Signature)]) != ID3Signature {
		return 0, false
	}
	for _, b := range header[6:ID3HeaderSize] {
		if b&0x80 != 0 {
			return 0, false
		}
		size = size<<7 | int64(b)
	}
	size += ID3HeaderSize
	if header[3] == 4 && header[5]&0x10 != 0 {
		size += ID3HeaderSize
	}
	return size, true
}

// LeadingID3v2Size checks the ID3v2 header syntax before using the tag to
// locate the beginning of an audio stream.
func LeadingID3v2Size(header []byte) (size int64, ok bool) {
	size, ok = ID3v2Size(header)
	if !ok {
		return 0, false
	}
	version := header[3]
	if version < 2 || version > 4 || header[4] == 0xff || header[5]&(0xff>>version) != 0 {
		return 0, false
	}
	return size, true
}

const (
	// HeaderSize is the size of a Layer III frame header in bytes.
	HeaderSize = 4

	// Cover free-format streams up to 640 kb/s at 8 kHz.
	maxFreeFrameBytes   = 5760
	freeFormatLookahead = 2*(maxFreeFrameBytes+1) + HeaderSize
)

// IsLayerIIIHeader recognizes a possible Layer III frame, including free format.
func IsLayerIIIHeader(header []byte) bool {
	return len(header) >= HeaderSize && header[0] == 0xff && header[1]&0xe6 == 0xe2 &&
		(header[1]>>3)&3 != 1 && header[2]>>4 != 15 && header[2]&0x0c != 0x0c
}

func freeFormatHeader(header []byte) bool {
	return header[2]>>4 == 0
}

// Probe checks consecutive Layer III headers starting at offset. It reports
// their common sample rate or zero when they do not identify an MP3 stream.
func Probe(source io.ReaderAt, size, offset int64) (sampleRate int, err error) {
	if size < HeaderSize || offset < 0 || offset > size-HeaderSize {
		return 0, nil
	}
	var header [HeaderSize]byte
	if _, err := source.ReadAt(header[:], offset); err != nil {
		return 0, err
	}
	if !IsLayerIIIHeader(header[:]) {
		return 0, nil
	}
	if freeFormatHeader(header[:]) {
		var prefix [freeFormatLookahead]byte
		n, err := source.ReadAt(prefix[:min(int64(len(prefix)), size-offset)], offset)
		if err != nil && !probeEOF(err) {
			return 0, err
		}
		if inferFreeFormatSize(prefix[:n]) == 0 {
			return 0, nil
		}
		info, _, err := layerIIIDecodeHeader(header[:], 1)
		return info.SampleRate, err
	}
	info, sideStart, err := layerIIIDecodeHeader(header[:], 0)
	if err != nil || info.Bytes < sideStart+info.sideInfoBytes() || int64(info.Bytes) > size-offset-HeaderSize {
		return 0, nil
	}
	if _, err := source.ReadAt(header[:], offset+int64(info.Bytes)); err != nil {
		return 0, err
	}
	next, sideStart, err := layerIIIDecodeHeader(header[:], 0)
	if err != nil || next.Bytes < sideStart+next.sideInfoBytes() || next.SampleRate != info.SampleRate {
		return 0, nil
	}
	return info.SampleRate, nil
}

// inferFreeFormatSize requires three compatible headers at offsets consistent
// with one unpadded frame size. Padding can differ on each frame.
func inferFreeFormatSize(prefix []byte) int {
	first, sideStart, err := layerIIIDecodeHeader(prefix, 1)
	if err != nil {
		return 0
	}
	firstPadding := int((prefix[2] >> 1) & 1)
	limit := min(maxFreeFrameBytes+firstPadding, len(prefix)-HeaderSize)
	for second := sideStart + first.sideInfoBytes(); second <= limit; second++ {
		header := prefix[second:]
		if !matchingFreeHeader(prefix, header) {
			continue
		}
		base := second - firstPadding
		next, sideStart, err := layerIIIDecodeHeader(header, base)
		if err != nil || next.Bytes < sideStart+next.sideInfoBytes() {
			continue
		}
		third := second + next.Bytes
		if third > len(prefix)-HeaderSize || !matchingFreeHeader(prefix, prefix[third:]) {
			continue
		}
		next, sideStart, err = layerIIIDecodeHeader(prefix[third:], base)
		if err == nil && next.Bytes >= sideStart+next.sideInfoBytes() {
			return base
		}
	}
	return 0
}

func matchingFreeHeader(first, next []byte) bool {
	return IsLayerIIIHeader(next) && freeFormatHeader(next) &&
		(first[1]^next[1])&0xfe == 0 && (first[2]^next[2])&0x0c == 0
}

// ProbeAfterID3 finds the first pair of consecutive Layer III headers within
// 4 KiB of the end of a validated, leading ID3v2 tag.
func ProbeAfterID3(source io.ReaderAt, size, tagEnd int64) (offset int64, sampleRate int, err error) {
	rate, err := Probe(source, size, tagEnd)
	if rate != 0 || err != nil && !probeEOF(err) {
		return tagEnd, rate, err
	}
	const maxPrefix = 4 << 10
	if tagEnd < 0 || size < HeaderSize || tagEnd >= size-HeaderSize {
		return 0, 0, nil
	}
	var prefix [maxPrefix + HeaderSize]byte
	n, err := source.ReadAt(prefix[:min(int64(len(prefix)), size-tagEnd)], tagEnd)
	if err != nil && !probeEOF(err) {
		return 0, 0, err
	}
	for i := 1; i <= n-HeaderSize; i++ {
		if !IsLayerIIIHeader(prefix[i:n]) {
			continue
		}
		offset := tagEnd + int64(i)
		rate, err := Probe(source, size, offset)
		if rate != 0 || err != nil && !probeEOF(err) {
			return offset, rate, err
		}
	}
	return 0, 0, nil
}

func probeEOF(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
