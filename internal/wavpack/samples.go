package wavpack

import (
	"encoding/binary"
	"math"
	"math/bits"
)

const (
	wvFloatNegativeZeros = 1 << 4
	wvFloatShiftOnes     = 1 << 0
	wvFloatShiftSame     = 1 << 1
	wvFloatShiftSent     = 1 << 2
	wvFloatZerosSent     = 1 << 3
)

type wavPackSamples struct {
	extra       wavPackBits
	flags       uint32
	info        [4]byte
	wantCRC     uint32
	crc         uint32
	maxWidth    int
	minZeros    int
	maxOnes     int
	sampleShift int
	redundancy  int
	pattern     int
	lossy       bool
}

func (s *wavPackSamples) init(info, extra []byte, modern bool) error {
	s.crc = math.MaxUint32
	if s.flags&(wvFloat|wvExtended) != 0 {
		if len(info) != 4 {
			return wavPackInvalid("missing PCM sample reconstruction metadata")
		}
		copy(s.info[:], info)
	}
	if len(extra) > 0 {
		if len(extra) <= 4 || len(extra)%2 != 0 {
			return wavPackInvalid("invalid sample extension bitstream")
		}
		s.wantCRC = binary.LittleEndian.Uint32(extra)
		s.extra.bytes = extra[4:]
		if modern {
			if s.flags&wvFloat != 0 {
				s.minZeros, s.maxOnes = int(s.extra.read(5)), int(s.extra.read(5))
			} else {
				s.maxWidth = int(s.extra.read(5))
			}
		}
	}

	if s.flags&wvFloat != 0 {
		if s.info[1] > 31 {
			return wavPackInvalid("invalid floating-point significand shift")
		}
		return nil
	}
	s.sampleShift = int(s.flags >> 13 & 31)
	for i, count := range s.info[1:] {
		if count == 0 {
			continue
		}
		if s.redundancy != 0 {
			return wavPackInvalid("conflicting integer padding patterns")
		}
		s.pattern, s.redundancy = i, int(count)
	}
	if s.sampleShift+s.redundancy+int(s.info[0]) > 31 {
		return wavPackInvalid("invalid integer sample shift")
	}
	if s.extra.bytes == nil {
		if s.info[0] != 0 {
			s.sampleShift += int(s.info[0]) + s.redundancy
			s.redundancy = 0
		} else if s.lossy && s.flags&3 == 3 && s.sampleShift < 8 {
			// A lossy 32-bit block can discard padding as part of clipping.
			padding := min(s.redundancy, 8-s.sampleShift)
			s.redundancy -= padding
			s.sampleShift += padding
		}
	}
	return nil
}

func (s *wavPackSamples) integer(sample int32) int32 {
	if s.extra.bytes != nil && s.info[0] != 0 {
		width := int(s.info[0])
		available := width
		if s.maxWidth != 0 {
			magnitude := max(sample, ^sample)
			available = min(width, max(s.maxWidth-bits.Len32(uint32(magnitude)), 0))
		}
		sample = int32((uint32(sample)<<available | s.extra.read(available)) << (width - available))
	}
	switch s.pattern {
	case 0:
		sample <<= s.redundancy
	case 1:
		sample = ((sample + 1) << s.redundancy) - 1
	case 2:
		low := sample & 1
		sample = ((sample + low) << s.redundancy) - low
	}
	if s.extra.bytes != nil {
		s.crc = s.crc*9 + uint32(sample&0xffff)*3 + uint32(sample)>>16
	}
	if s.lossy {
		signBit := (int(s.flags&3)+1)*8 - 1
		lower, upper := int32(-1)<<signBit, int32(1<<signBit-1)
		sample = min(max(sample, lower>>s.sampleShift), upper>>s.sampleShift)
	}
	// The input wrapper can store valid bits left aligned. The audio API
	// uses right-justified codes, so only restore shifts added by the codec.
	return sample << (s.sampleShift - int(s.flags>>13&31))
}

func (s *wavPackSamples) floating(sample int32) float32 {
	const fractionMask = 1<<23 - 1
	flags := s.info[0]
	exp := int(s.info[2])
	aux := s.extra.bytes != nil
	var fraction, sign uint32
	switch sample {
	case 0:
		if aux && flags&wvFloatZerosSent != 0 {
			if s.extra.read(1) != 0 {
				fraction = s.extra.read(23)
				if exp >= 25 {
					exp = int(s.extra.read(8))
				} else {
					exp = 0
				}
				sign = s.extra.read(1)
				break
			}
			if flags&wvFloatNegativeZeros != 0 {
				sign = s.extra.read(1)
			}
		}
		exp = 0
	default:
		shifted := sample << s.info[1]
		magnitude := uint32(shifted)
		if shifted < 0 {
			sign = 1
			magnitude = uint32(-shifted)
		}
		if aux && magnitude == 1<<24 {
			exp = 255
			if s.extra.read(1) != 0 {
				fraction = s.extra.read(23)
			}
			break
		}
		if !aux && magnitude >= 1<<24 {
			shift := bits.Len32(magnitude) - 24
			magnitude >>= shift
			exp += shift
		} else if exp > 0 && magnitude < 1<<23 {
			shift := min(24-bits.Len32(magnitude), exp-1)
			magnitude <<= shift
			exp -= shift
			if magnitude < 1<<23 {
				exp = 0
			}
			switch {
			case shift == 0:
			case flags&wvFloatShiftOnes != 0,
				aux && flags&wvFloatShiftSame != 0 && s.extra.read(1) != 0:
				magnitude |= 1<<shift - 1
			case aux && flags&wvFloatShiftSent != 0:
				zeros := s.minZeros
				if s.maxOnes != 0 {
					zeros = max(zeros, shift-s.maxOnes)
				}
				zeros = min(zeros, shift)
				magnitude |= s.extra.read(shift-zeros) << zeros
			}
		}
		fraction = magnitude & fractionMask
	}

	exponent := uint32(exp) & 255
	if aux {
		s.crc = s.crc*27 + fraction*9 + exponent*3 + sign
	}
	return math.Float32frombits(sign<<31 | exponent<<23 | fraction)
}

func (s *wavPackSamples) valid() bool {
	return !s.extra.bad && (s.extra.bytes == nil || s.crc == s.wantCRC)
}
