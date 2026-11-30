package flac

import (
	"errors"
	"io"
	"slices"
)

// Frame contains decoded PCM. Its channel planes are borrowed until the next decode.
type Frame struct {
	BlockSize     int
	SampleRate    int
	BitsPerSample int
	Channels      [][]int32

	wide  [2][]int64
	pcm   []int32
	views [8][]int32
}

// Decode reads one RFC 9639 frame and publishes its samples after both checksums
// have been verified. EOF reports the end of input between frames.
func Decode(r *Reader, info StreamInfo, output *Frame) error {
	r.beginFrame()
	defer func() { r.inFrame = false }()

	header, err := readFrameHeader(r, info)
	if err != nil {
		return err
	}

	count := header.blockSize * header.channels
	output.wide[0] = slices.Grow(output.wide[0][:0], header.blockSize)[:header.blockSize]
	if header.assignment >= 8 {
		output.wide[1] = slices.Grow(output.wide[1][:0], header.blockSize)[:header.blockSize]
	}
	output.pcm = slices.Grow(output.pcm[:0], count)[:count]
	invalidSample, err := decodeFrameSubframes(r, header, &output.wide, output.pcm)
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
		return ErrUnsupported
	}
	if invalidSample {
		return ErrSampleOutOfRange
	}

	if header.assignment >= 8 {
		if err := writeStereoPCM(output.pcm, output.wide[0], output.wide[1], header); err != nil {
			return err
		}
	}
	for channel := range header.channels {
		start := channel * header.blockSize
		end := start + header.blockSize
		output.views[channel] = output.pcm[start:end:end]
	}
	clear(output.views[header.channels:])
	output.BlockSize = header.blockSize
	output.SampleRate = header.sampleRate
	output.BitsPerSample = header.depth
	output.Channels = output.views[:header.channels:header.channels]
	return nil
}

func frameDataError(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func decodeFrameSubframes(r *Reader, header frameHeader, wide *[2][]int64, pcm []int32) (bool, error) {
	invalidSample := false
	for channel := range header.channels {
		depth := header.depth
		switch {
		case header.assignment == 9 && channel == 0:
			depth++
		case (header.assignment == 8 || header.assignment == 10) && channel == 1:
			depth++
		}

		samples := wide[0]
		if header.assignment >= 8 && channel == 1 {
			samples = wide[1]
		}
		if err := readSubframe(r, samples, depth); err != nil {
			if !errors.Is(err, ErrSampleOutOfRange) {
				return false, err
			}
			// The entire subframe has been consumed. Finish the frame so a
			// checksum failure takes precedence over invalid sample values.
			invalidSample = true
			continue
		}

		if header.assignment < 8 {
			// The subframe already checked its sample width. Reuse the wide
			// scratch for the next channel after narrowing the valid samples.
			start := channel * header.blockSize
			plane := pcm[start : start+header.blockSize]
			for i, sample := range samples {
				plane[i] = int32(sample)
			}
		}
	}
	return invalidSample, nil
}

// RFC 9639 section 4.2 stores the difference left - right in the side plane.
func writeStereoPCM(pcm []int32, first, second []int64, header frameHeader) error {
	left, right := pcm[:header.blockSize], pcm[header.blockSize:]
	bound := int64(1) << (header.depth - 1)
	switch header.assignment {
	case 8:
		for i, sample := range first {
			derived := sample - second[i]
			if derived < -bound || derived >= bound {
				return ErrSampleOutOfRange
			}
			left[i], right[i] = int32(sample), int32(derived)
		}
	case 9:
		for i, sample := range second {
			derived := first[i] + sample
			if derived < -bound || derived >= bound {
				return ErrSampleOutOfRange
			}
			left[i], right[i] = int32(derived), int32(sample)
		}
	case 10:
		for i, mid := range first {
			side := second[i]
			sum := (mid << 1) | (side & 1)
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
