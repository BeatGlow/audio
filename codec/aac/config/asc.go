// Package config reads MPEG-4 AAC AudioSpecificConfig without PCM decoding.
package config

import (
	"errors"
	"fmt"
)

// ProgramElement names an SCE or CPE by its bitstream element tag.
type ProgramElement struct {
	Pair bool
	Tag  int
}

// ASC describes an MPEG-4 AAC AudioSpecificConfig. SBR and PS are 1 when
// signalled present, 0 when signalled absent and -1 when unspecified.
type ASC struct {
	ObjectType                 int
	SamplingFrequencyIndex     int
	SamplingFrequency          int
	ChannelConfiguration       int
	ExtensionSamplingFrequency int
	FrameLengthFlag            bool
	SBR, PS                    int

	Program         []ProgramElement
	ProgramChannels int
	ProgramLFE      int
}

// AllowsImplicitPS reports whether an in-band PS extension can widen the core.
func (a *ASC) AllowsImplicitPS() bool {
	mono := a.ChannelConfiguration == 1 || a.ChannelConfiguration == 0 && a.ProgramChannels == 1
	return a.SBR == 1 && a.PS < 0 && mono
}

// ParseASC reads hierarchical and backward-compatible AAC signalling.
// ISO/IEC 14496-3:2009, 1.6.2.1 and 4.4.1.
func ParseASC(data []byte) (*ASC, error) {
	b := &Bits{Reader: NewBitWindow(data)}
	a := &ASC{SBR: -1, PS: -1}
	a.ObjectType = readObjectType(b)
	a.SamplingFrequencyIndex, a.SamplingFrequency = readFrequency(b)
	a.ChannelConfiguration = b.Uint(4)

	const sbr, parametricStereo = 5, 29
	if a.ObjectType == sbr || a.ObjectType == parametricStereo {
		a.SBR = 1
		if a.ObjectType == parametricStereo {
			a.PS = 1
		}
		_, a.ExtensionSamplingFrequency = readFrequency(b)
		a.ObjectType = readObjectType(b)
	}
	if b.Err != nil {
		return nil, fmt.Errorf("AAC AudioSpecificConfig: %w", b.Err)
	}
	if a.ObjectType != 2 {
		return a, unsupportedf("AAC object type %d", a.ObjectType)
	}
	a.FrameLengthFlag = b.Uint(1) != 0
	dependsOnCore := b.Uint(1) != 0
	if dependsOnCore {
		b.Uint(14) // Core coder delay.
	}
	extended := b.Uint(1) != 0
	if a.ChannelConfiguration == 0 {
		a.readProgram(b)
	}
	if extended && b.Uint(1) != 0 {
		return a, unsupportedf("AAC GASpecificConfig extensionFlag3")
	}
	if a.SBR < 0 && b.Reader.Remaining() >= 16 && b.Uint(11) == 0x2b7 && readObjectType(b) == sbr {
		a.SBR = b.Uint(1)
		if a.SBR == 1 {
			_, a.ExtensionSamplingFrequency = readFrequency(b)
			if b.Reader.Remaining() >= 12 && b.Uint(11) == 0x548 {
				a.PS = b.Uint(1)
			}
		}
	}
	if b.Err != nil {
		return a, fmt.Errorf("AAC AudioSpecificConfig: %w", b.Err)
	}
	if dependsOnCore {
		return a, unsupportedf("separate AAC core coder")
	}
	if a.SamplingFrequency == 0 || a.SBR == 1 && a.ExtensionSamplingFrequency == 0 {
		return a, unsupportedf("reserved AAC sampling frequency")
	}
	return a, nil
}

func readObjectType(b *Bits) int {
	value := b.Uint(5)
	if value == 31 {
		value = 32 + b.Uint(6)
	}
	return value
}

func readFrequency(b *Bits) (index, rate int) {
	index = b.Uint(4)
	if index == 15 {
		return index, b.Uint(24)
	}
	rates := [...]int{96000, 88200, 64000, 48000, 44100, 32000, 24000,
		22050, 16000, 12000, 11025, 8000, 7350}
	if index < len(rates) {
		rate = rates[index]
	}
	return index, rate
}

// readProgram consumes program_config_element(), including byte alignment
// and its comment, before the optional sync extension.
func (a *ASC) readProgram(b *Bits) {
	b.Skip(4 + 2 + 4) // Program tag, object type, sample-rate index.
	front, side, back := b.Uint(4), b.Uint(4), b.Uint(4)
	lfe, data, coupling := b.Uint(2), b.Uint(3), b.Uint(4)
	for _, width := range [...]int{4, 4, 3} {
		if b.Uint(1) != 0 {
			b.Skip(width)
		}
	}
	a.ProgramChannels, a.ProgramLFE = lfe, lfe
	for range front + side + back {
		pair, tag := b.Uint(1) != 0, b.Uint(4)
		a.Program = append(a.Program, ProgramElement{Pair: pair, Tag: tag})
		a.ProgramChannels++
		if pair {
			a.ProgramChannels++
		}
	}
	b.Skip(4*lfe + 4*data + 5*coupling)
	b.Skip(-b.Reader.Position() & 7)
	b.Skip(8 * b.Uint(8))
	if a.ProgramChannels == 0 && b.Err == nil {
		b.Err = errors.New("AAC program contains no audio channels")
	}
}

func unsupportedf(format string, args ...any) error {
	return fmt.Errorf("%w: AAC: %s", errors.ErrUnsupported, fmt.Sprintf(format, args...))
}
