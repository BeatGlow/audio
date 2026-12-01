package flac

import (
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio/codec/flac/header"
)

// Only a 32-bit stereo frame can need a 33-bit side plane.
type frameSample interface {
	int32 | int64
}

// Frame contains decoded PCM. Its channel planes are borrowed until the next decode.
type Frame struct {
	BlockSize     int
	SampleRate    int
	BitsPerSample int
	Channels      [][]int32

	side  []int64
	pcm   []int32
	views [8][]int32
}

// Decode reads one RFC 9639 frame and publishes its samples after both checksums
// have been verified. EOF reports the end of input between frames.
func Decode(r *Reader, info header.StreamInfo, output *Frame) error {
	r.beginFrame()
	defer func() { r.inFrame = false }()

	frameInfo, err := readFrameHeader(r, info)
	if err != nil {
		return err
	}

	count := frameInfo.blockSize * frameInfo.channels
	output.pcm = slices.Grow(output.pcm[:0], count)[:count]
	sideChannel := -1
	if frameInfo.assignment == 9 {
		sideChannel = 0
	} else if frameInfo.assignment >= 8 {
		sideChannel = 1
	}
	if sideChannel >= 0 && frameInfo.depth == 32 {
		output.side = slices.Grow(output.side[:0], frameInfo.blockSize)[:frameInfo.blockSize]
	}
	invalidSample, err := output.decodeSubframes(r, frameInfo, sideChannel)
	if err != nil {
		return frameDataError(err)
	}

	padding, err := r.ReadBits(r.bits & 7)
	if err != nil {
		return frameDataError(err)
	}
	r.checkBytes()
	checksum := r.crc16
	r.inFrame = false
	stored, err := r.ReadBits(16)
	if err != nil {
		return frameDataError(err)
	}
	if uint16(stored) != checksum {
		return ErrCRCMismatch
	}
	if padding != 0 {
		return header.ErrUnsupported
	}
	if invalidSample {
		return ErrSampleOutOfRange
	}

	if sideChannel >= 0 {
		left, right := output.pcm[:frameInfo.blockSize], output.pcm[frameInfo.blockSize:]
		switch {
		case frameInfo.depth < 32:
			err = writeStereoPCM(output.pcm, left, right, frameInfo)
		case sideChannel == 0:
			err = writeStereoPCM(output.pcm, output.side, right, frameInfo)
		default:
			err = writeStereoPCM(output.pcm, left, output.side, frameInfo)
		}
		if err != nil {
			return err
		}
	}
	for channel := range frameInfo.channels {
		start := channel * frameInfo.blockSize
		end := start + frameInfo.blockSize
		output.views[channel] = output.pcm[start:end:end]
	}
	clear(output.views[frameInfo.channels:])
	output.BlockSize = frameInfo.blockSize
	output.SampleRate = frameInfo.sampleRate
	output.BitsPerSample = frameInfo.depth
	output.Channels = output.views[:frameInfo.channels:frameInfo.channels]
	return nil
}

func frameDataError(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (output *Frame) decodeSubframes(r *Reader, header frameHeader, sideChannel int) (bool, error) {
	invalidSample := false
	for channel := range header.channels {
		depth := header.depth
		if channel == sideChannel {
			depth++
		}

		var err error
		if depth == 33 {
			err = readSubframe(r, output.side, depth)
		} else {
			start := channel * header.blockSize
			err = readSubframe(r, output.pcm[start:start+header.blockSize], depth)
		}
		if err != nil {
			if !errors.Is(err, ErrSampleOutOfRange) {
				return false, err
			}
			// The entire subframe has been consumed. Finish the frame so a
			// checksum failure takes precedence over invalid sample values.
			invalidSample = true
		}
	}
	return invalidSample, nil
}

// RFC 9639 section 4.2 stores the difference left - right in the side plane.
func writeStereoPCM[L, R frameSample](pcm []int32, first []L, second []R, header frameHeader) error {
	left, right := pcm[:header.blockSize], pcm[header.blockSize:]
	bound := int64(1) << (header.depth - 1)
	switch header.assignment {
	case 8:
		for i, sample := range first {
			derived := int64(sample) - int64(second[i])
			if derived < -bound || derived >= bound {
				return ErrSampleOutOfRange
			}
			left[i], right[i] = int32(sample), int32(derived)
		}
	case 9:
		for i, sample := range second {
			derived := int64(first[i]) + int64(sample)
			if derived < -bound || derived >= bound {
				return ErrSampleOutOfRange
			}
			left[i], right[i] = int32(derived), int32(sample)
		}
	case 10:
		for i, mid := range first {
			side := int64(second[i])
			sum := (int64(mid) << 1) | (side & 1)
			l, r := (sum+side)>>1, (sum-side)>>1
			if l < -bound || l >= bound || r < -bound || r >= bound {
				return ErrSampleOutOfRange
			}
			left[i], right[i] = int32(l), int32(r)
		}
	}
	return nil
}

// RFC 9639 section 9.3: x^16 + x^15 + x^2 + 1.
var frameCRC16Table = func() [256]uint16 {
	var table [256]uint16
	for index := range table {
		value := uint16(index) << 8
		for range 8 {
			if value&0x8000 != 0 {
				value = value<<1 ^ 0x8005
			} else {
				value <<= 1
			}
		}
		table[index] = value
	}
	return table
}()
