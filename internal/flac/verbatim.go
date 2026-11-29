package flac

import "encoding/binary"

func readVerbatim[T Sample](br *Reader, dst []T, depth int) error {
	if samples, ok := any(dst).([]int32); ok && br.ByteAligned() && (depth == 16 || depth == 24) {
		return readByteAlignedVerbatim(br, samples, depth/8)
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
