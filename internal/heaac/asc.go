package heaac

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/internal/aaclc"
)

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

	program         []aaclc.ProgramElement
	programChannels int
	programLFE      int
}

// AllowsImplicitPS reports whether an in-band PS extension can widen the core.
func (a *ASC) AllowsImplicitPS() bool {
	mono := a.ChannelConfiguration == 1 || a.ChannelConfiguration == 0 && a.programChannels == 1
	return a.SBR == 1 && a.PS < 0 && mono
}

// NewCoreDecoder configures AAC-LC using either a standard channel
// configuration or the element tags from a mono/stereo program configuration.
func (a *ASC) NewCoreDecoder() (*aaclc.Decoder, error) {
	if a == nil || a.ObjectType != 2 {
		return nil, unsupportedf("an AAC-LC core is required")
	}
	if a.FrameLengthFlag {
		return nil, unsupportedf("960-sample AAC frames")
	}
	if a.ChannelConfiguration != 0 {
		return aaclc.NewDecoder(a.SamplingFrequency, a.ChannelConfiguration)
	}
	if a.programLFE != 0 || a.programChannels > 2 {
		return nil, unsupportedf("program configuration with %d channels including %d LFE",
			a.programChannels, a.programLFE)
	}
	return aaclc.NewProgramDecoder(a.SamplingFrequency, a.program)
}

// ParseASC reads hierarchical and backward-compatible AAC signalling.
// ISO/IEC 14496-3:2009, 1.6.2.1 and 4.4.1.
func ParseASC(data []byte) (*ASC, error) {
	b := &bitr{r: newExtensionBits(data)}
	a := &ASC{SBR: -1, PS: -1}
	a.ObjectType = readObjectType(b)
	a.SamplingFrequencyIndex, a.SamplingFrequency = readFrequency(b)
	a.ChannelConfiguration = b.u(4)

	const sbr, parametricStereo = 5, 29
	if a.ObjectType == sbr || a.ObjectType == parametricStereo {
		a.SBR = 1
		if a.ObjectType == parametricStereo {
			a.PS = 1
		}
		_, a.ExtensionSamplingFrequency = readFrequency(b)
		a.ObjectType = readObjectType(b)
	}
	if b.err != nil {
		return nil, fmt.Errorf("AAC AudioSpecificConfig: %w", b.err)
	}
	if a.ObjectType != 2 {
		return a, unsupportedf("AAC object type %d", a.ObjectType)
	}
	a.FrameLengthFlag = b.u(1) != 0
	dependsOnCore := b.u(1) != 0
	if dependsOnCore {
		b.u(14) // Core coder delay.
	}
	extended := b.u(1) != 0
	if a.ChannelConfiguration == 0 {
		a.readProgram(b)
	}
	if extended && b.u(1) != 0 {
		return a, unsupportedf("AAC GASpecificConfig extensionFlag3")
	}
	if a.SBR < 0 && b.r.Remaining() >= 16 && b.u(11) == 0x2b7 && readObjectType(b) == sbr {
		a.SBR = b.u(1)
		if a.SBR == 1 {
			_, a.ExtensionSamplingFrequency = readFrequency(b)
			if b.r.Remaining() >= 12 && b.u(11) == 0x548 {
				a.PS = b.u(1)
			}
		}
	}
	if b.err != nil {
		return a, fmt.Errorf("AAC AudioSpecificConfig: %w", b.err)
	}
	if dependsOnCore {
		return a, unsupportedf("separate AAC core coder")
	}
	if a.SamplingFrequency == 0 || a.SBR == 1 && a.ExtensionSamplingFrequency == 0 {
		return a, unsupportedf("reserved AAC sampling frequency")
	}
	return a, nil
}

func readObjectType(b *bitr) int {
	value := b.u(5)
	if value == 31 {
		value = 32 + b.u(6)
	}
	return value
}

func readFrequency(b *bitr) (index, rate int) {
	index = b.u(4)
	if index == 15 {
		return index, b.u(24)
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
func (a *ASC) readProgram(b *bitr) {
	b.skip(4 + 2 + 4) // Program tag, object type, sample-rate index.
	front, side, back := b.u(4), b.u(4), b.u(4)
	lfe, data, coupling := b.u(2), b.u(3), b.u(4)
	for _, width := range [...]int{4, 4, 3} {
		if b.u(1) != 0 {
			b.skip(width)
		}
	}
	a.programChannels, a.programLFE = lfe, lfe
	for range front + side + back {
		pair, tag := b.u(1) != 0, b.u(4)
		a.program = append(a.program, aaclc.ProgramElement{Pair: pair, Tag: tag})
		a.programChannels++
		if pair {
			a.programChannels++
		}
	}
	b.skip(4*lfe + 4*data + 5*coupling)
	b.skip(-b.r.Position() & 7)
	b.skip(8 * b.u(8))
	if a.programChannels == 0 && b.err == nil {
		b.err = errors.New("AAC program contains no audio channels")
	}
}
