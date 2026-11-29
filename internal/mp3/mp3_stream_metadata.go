package mp3

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Bound leading tag traversal even when the reader cannot seek.
const (
	maxLeadingTags     = 8
	maxLeadingTagBytes = (1 << 28) + 2*ID3HeaderSize
	id3v1Size          = 128
	lameDecoderDelay   = 529
)

// isTrailer recognizes a boundary where metadata or padding follows audio.
// There may be more audio after the recognized bytes.
func isTrailer(input []byte) bool {
	return trailerPrefixSize(input) != 0
}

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
		if frameSize, _ := FrameFormat(input[size:]); frameSize != 0 {
			return size
		}
	case 'T':
		if len(input) >= id3v1Size && string(input[:3]) == "TAG" {
			return id3v1Size
		}
	case 'I':
		if size, ok := ID3v2Size(input); ok {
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

func skipID3(source *bufio.Reader) error {
	var total int64
	for range maxLeadingTags {
		header, err := source.Peek(ID3HeaderSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(header) < 3 || string(header[:3]) != "ID3" {
			return nil
		}
		size, ok := ID3v2Size(header)
		if !ok || total+size > maxLeadingTagBytes {
			return fmt.Errorf("%w: invalid leading ID3 tag", ErrCorruptStream)
		}
		if _, err := source.Discard(int(size)); err != nil {
			return fmt.Errorf("skip MP3 ID3 tag: %w", err)
		}
		total += size
	}
	return nil
}

func (d *StreamDecoder) applyMetadata(frame decodedFrame) bool {
	data, info := frame.bytes, frame.info
	frames, lameOffset, xing := parseXing(data, info.SampleRateHz, info.Channels)
	if !xing {
		var vbri bool
		frames, vbri = parseVBRI(data)
		if !vbri {
			return false
		}
	}
	if frames == 0 || frames > maxFrames {
		return true
	}
	samplesPerFrame := maxSamplesPerFrame
	if info.SampleRateHz < 32_000 {
		samplesPerFrame /= 2
	}
	d.remainingSamples = int64(frames) * int64(samplesPerFrame)
	if xing {
		delay, padding, ok := parseLAME(data, lameOffset)
		if ok {
			d.headTrim = int64(delay + lameDecoderDelay)
			tailTrim := int64(max(padding-lameDecoderDelay, 0))
			d.remainingSamples = max(d.remainingSamples-d.headTrim-tailTrim, 0)
		}
	}
	d.frameCount, d.countKnown = d.remainingSamples, true
	return true
}

// Xing and Info tags follow the header, optional CRC and side information.
// Only the audio frame count and position of the LAME extension are needed.
func parseXing(frame []byte, sampleRate, channels int) (frames uint32, lameOffset int, ok bool) {
	if len(frame) < HeaderSize {
		return 0, 0, false
	}
	offset := HeaderSize + sideInfoSize(sampleRate, channels)
	if frame[1]&1 == 0 {
		offset += 2
	}
	if len(frame)-offset < 8 {
		return 0, 0, false
	}
	switch string(frame[offset : offset+4]) {
	case "Xing", "Info":
	default:
		return 0, 0, false
	}
	flags := binary.BigEndian.Uint32(frame[offset+4:])
	offset += 8
	if flags&1 != 0 {
		if len(frame)-offset < 4 {
			return 0, 0, false
		}
		frames = binary.BigEndian.Uint32(frame[offset:])
		offset += 4
	}
	if flags&2 != 0 {
		offset += 4 // byte count
	}
	if flags&4 != 0 {
		offset += 100 // seek table
	}
	if flags&8 != 0 {
		offset += 4 // quality
	}
	if offset > len(frame) {
		return 0, 0, false
	}
	return frames, offset, true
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

func parseVBRI(frame []byte) (frames uint32, ok bool) {
	const offset = HeaderSize + 32
	if len(frame) < offset+26 || string(frame[offset:offset+4]) != "VBRI" {
		return 0, false
	}
	return binary.BigEndian.Uint32(frame[offset+14:]), true
}
