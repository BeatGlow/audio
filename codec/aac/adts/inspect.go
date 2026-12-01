package adts

import (
	"io"

	"github.com/Eyevinn/mp4ff/aac"
)

// SampleRate reads the encoded rate from consecutive ADTS frame headers.
// An input containing exactly one complete frame also identifies its rate.
func SampleRate(file io.ReaderAt, size, offset int64) int {
	var header [HeaderSize]byte
	if offset < 0 || size < HeaderSize || offset > size-HeaderSize {
		return 0
	}
	if _, err := file.ReadAt(header[:], offset); err != nil {
		return 0
	}
	rate, length := frameRateAndLength(header[:])
	if rate == 0 || length == 0 {
		return 0
	}
	remaining := size - offset - int64(length)
	if remaining == 0 {
		return rate
	}
	if remaining < HeaderSize {
		return 0
	}
	if _, err := file.ReadAt(header[:], offset+int64(length)); err != nil {
		return 0
	}
	if nextRate, _ := frameRateAndLength(header[:]); rate == nextRate {
		return rate
	}
	return 0
}

func frameRateAndLength(header []byte) (int, int) {
	frame, err := Parse(header)
	if err != nil || frame.FrameLength == frame.PayloadOffset() {
		return 0, 0
	}
	return aac.FrequencyTable[frame.SamplingFrequencyIndex], frame.FrameLength
}
