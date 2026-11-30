package flac

import "encoding/binary"

func readVerbatim[T Sample](br *Reader, dst []T, depth int) error {
	if br.ByteAligned() {
		if samples, ok := any(dst).([]int32); ok && (depth == 16 || depth == 24) {
			return readByteAlignedVerbatim(br, samples, depth/8)
		}
		if samples, ok := any(dst).([]int64); ok && depth == 32 {
			return readByteAlignedVerbatim32(br, samples)
		}
	}
	for i := range dst {
		value, err := br.ReadSigned(uint(depth))
		if err != nil {
			return err
		}
		dst[i] = T(value)
	}
	return nil
}

func readByteAlignedVerbatim(br *Reader, dst []int32, width int) error {
	for len(dst) != 0 {
		data := br.takeSamples(len(dst), width)
		if len(data) == 0 {
			// A sample straddles a refill or ends at EOF.
			value, err := br.ReadSigned(uint(width * 8))
			if err != nil {
				return err
			}
			dst[0] = int32(value)
			dst = dst[1:]
			continue
		}
		count := len(data) / width
		if width == 2 {
			unpack16(dst[:count], data)
		} else {
			unpack24(dst[:count], data)
		}
		dst = dst[count:]
	}
	return nil
}

// Aligned 32-bit samples can be sign-extended directly from the input buffer.
func readByteAlignedVerbatim32(br *Reader, dst []int64) error {
	const width = 4
	for len(dst) != 0 {
		data := br.takeSamples(len(dst), width)
		if len(data) == 0 {
			// A sample straddles a refill or ends at EOF.
			value, err := br.ReadSigned(width * 8)
			if err != nil {
				return err
			}
			dst[0] = value
			dst = dst[1:]
			continue
		}
		count := len(data) / width
		for i := range count {
			dst[i] = int64(int32(binary.BigEndian.Uint32(data)))
			data = data[width:]
		}
		dst = dst[count:]
	}
	return nil
}

func unpack16Go(dst []int32, src []byte) {
	for i := range dst {
		dst[i] = int32(int16(binary.BigEndian.Uint16(src)))
		src = src[2:]
	}
}

func unpack24Go(dst []int32, src []byte) {
	for i := range dst {
		dst[i] = int32(src[0])<<24>>8 | int32(src[1])<<8 | int32(src[2])
		src = src[3:]
	}
}
