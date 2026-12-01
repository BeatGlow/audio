// Package header reads MPEG Layer III frame headers.
package header

import (
	"errors"
	"fmt"
	"io"
)

// Identifier is the registered MP3 codec name.
const Identifier = "MP3"

const mpeg1 = 3

var (
	// ErrCorruptStream indicates invalid MP3 frame data.
	ErrCorruptStream = errors.New("corrupt MP3 stream")
	// ErrLayerIIIFrameProfile indicates an unsupported Layer III frame.
	ErrLayerIIIFrameProfile = errors.New("unsupported MPEG Layer III frame profile")
)

const (
	// HeaderSize is the size of a Layer III frame header in bytes.
	HeaderSize = 4

	// Cover free-format streams up to 640 kb/s at 8 kHz.
	maxFreeFrameBytes = 5760
	// FreeFormatLookahead is the maximum prefix used to infer frame size.
	FreeFormatLookahead = 2*(maxFreeFrameBytes+1) + HeaderSize
)

// IsLayerIIIHeader recognizes a possible Layer III frame, including free format.
func IsLayerIIIHeader(header []byte) bool {
	return len(header) >= HeaderSize && header[0] == 0xff && header[1]&0xe6 == 0xe2 &&
		(header[1]>>3)&3 != 1 && header[2]>>4 != 15 && header[2]&0x0c != 0x0c
}

// IsFreeFormat reports whether a Layer III header omits its bitrate.
func IsFreeFormat(header []byte) bool {
	return len(header) >= HeaderSize && header[2]>>4 == 0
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
	if IsFreeFormat(header[:]) {
		var prefix [FreeFormatLookahead]byte
		n, err := source.ReadAt(prefix[:min(int64(len(prefix)), size-offset)], offset)
		if err != nil && !probeEOF(err) {
			return 0, err
		}
		if InferFreeFormatSize(prefix[:n]) == 0 {
			return 0, nil
		}
		info, _, err := Parse(header[:], 1)
		return info.SampleRate, err
	}
	info, sideStart, err := Parse(header[:], 0)
	if err != nil || info.Bytes < sideStart+info.SideInfoBytes() || int64(info.Bytes) > size-offset-HeaderSize {
		return 0, nil
	}
	if _, err := source.ReadAt(header[:], offset+int64(info.Bytes)); err != nil {
		return 0, err
	}
	next, sideStart, err := Parse(header[:], 0)
	if err != nil || next.Bytes < sideStart+next.SideInfoBytes() || next.SampleRate != info.SampleRate {
		return 0, nil
	}
	return info.SampleRate, nil
}

// InferFreeFormatSize requires three compatible headers at offsets consistent
// with one unpadded frame size. Padding can differ on each frame.
func InferFreeFormatSize(prefix []byte) int {
	first, sideStart, err := Parse(prefix, 1)
	if err != nil {
		return 0
	}
	firstPadding := int((prefix[2] >> 1) & 1)
	limit := min(maxFreeFrameBytes+firstPadding, len(prefix)-HeaderSize)
	for second := sideStart + first.SideInfoBytes(); second <= limit; second++ {
		header := prefix[second:]
		if !matchingFreeHeader(prefix, header) {
			continue
		}
		base := second - firstPadding
		next, sideStart, err := Parse(header, base)
		if err != nil || next.Bytes < sideStart+next.SideInfoBytes() {
			continue
		}
		third := second + next.Bytes
		if third > len(prefix)-HeaderSize || !matchingFreeHeader(prefix, prefix[third:]) {
			continue
		}
		next, sideStart, err = Parse(prefix[third:], base)
		if err == nil && next.Bytes >= sideStart+next.SideInfoBytes() {
			return base
		}
	}
	return 0
}

func matchingFreeHeader(first, next []byte) bool {
	return IsLayerIIIHeader(next) && IsFreeFormat(next) &&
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

// Frame describes the fields needed to locate and decode one Layer III frame.
type Frame struct {
	Bytes         int
	Samples       int // Per channel.
	SampleRate    int
	Bitrate       int   // Bits per second.
	Version       uint8 // Header version ID: 3 for MPEG-1, 2 for MPEG-2, 0 for MPEG-2.5.
	Channels      int
	ChannelMode   uint8
	ModeExtension uint8
}

// Header layout, rates, and frame length follow ISO/IEC 11172-3 and
// ISO/IEC 13818-3 sections 2.4.1.3 and 2.4.2.3. MPEG-2.5 uses the MPEG-2
// syntax at half its sample rate.
// Parse reads the frame geometry and the byte offset of side information.
func Parse(input []byte, unpaddedBytes int) (Frame, int, error) {
	if len(input) < HeaderSize {
		return Frame{}, 0, io.ErrUnexpectedEOF
	}
	if input[0] != 0xff || input[1]&0xe0 != 0xe0 {
		return Frame{}, 0, fmt.Errorf("%w: invalid frame sync", ErrCorruptStream)
	}
	version := (input[1] >> 3) & 3
	layer := (input[1] >> 1) & 3
	if version == 1 || layer == 0 {
		return Frame{}, 0, fmt.Errorf("%w: reserved version or layer", ErrCorruptStream)
	}
	if layer != 1 {
		return Frame{}, 0, ErrLayerIIIFrameProfile
	}
	bitrateIndex := input[2] >> 4
	rateIndex := (input[2] >> 2) & 3
	if bitrateIndex == 15 || rateIndex == 3 {
		return Frame{}, 0, fmt.Errorf("%w: reserved bitrate or sample rate", ErrCorruptStream)
	}
	if bitrateIndex == 0 && unpaddedBytes <= 0 {
		return Frame{}, 0, ErrLayerIIIFrameProfile
	}

	rates := [...]int{44_100, 48_000, 32_000}
	bitrates := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	rate := rates[rateIndex]
	samples := 1152
	if version != mpeg1 {
		bitrates = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
		samples = 576
		rate /= 2
		if version == 0 {
			rate /= 2
		}
	}
	bitrate := bitrates[bitrateIndex] * 1_000
	frameBytes := samples / 8 * bitrate / rate
	if bitrateIndex == 0 {
		if unpaddedBytes > maxFreeFrameBytes {
			return Frame{}, 0, ErrLayerIIIFrameProfile
		}
		frameBytes = unpaddedBytes
		bitrate = frameBytes * rate / (samples / 8)
	}
	mode := input[3] >> 6
	frame := Frame{
		Bytes:         frameBytes + int((input[2]>>1)&1),
		Samples:       samples,
		SampleRate:    rate,
		Bitrate:       bitrate,
		Version:       version,
		Channels:      2,
		ChannelMode:   mode,
		ModeExtension: (input[3] >> 4) & 3,
	}
	if mode == 3 {
		frame.Channels = 1
	}
	sideStart := HeaderSize
	if input[1]&1 == 0 {
		sideStart += 2
	}
	return frame, sideStart, nil
}

// SideInfoBytes reports the side information size for this frame.
func (f Frame) SideInfoBytes() int {
	if f.Version == mpeg1 {
		if f.Channels == 1 {
			return 17
		}
		return 32
	}
	if f.Channels == 1 {
		return 9
	}
	return 17
}
