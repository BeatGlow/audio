package heaac

import (
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
)

// NewCoreDecoder configures AAC-LC using either a standard channel
// configuration or the element tags from a mono/stereo program configuration.
func NewCoreDecoder(a *mpeg4audio.ASC) (*aaclc.Decoder, error) {
	if a == nil || a.ObjectType != 2 {
		return nil, unsupportedf("an AAC-LC core is required")
	}
	if a.FrameLengthFlag {
		return nil, unsupportedf("960-sample AAC frames")
	}
	if a.ChannelConfiguration != 0 {
		return aaclc.NewDecoder(a.SamplingFrequency, a.ChannelConfiguration)
	}
	if a.ProgramLFE != 0 || a.ProgramChannels > 2 {
		return nil, unsupportedf("program configuration with %d channels including %d LFE",
			a.ProgramChannels, a.ProgramLFE)
	}
	program := make([]aaclc.ProgramElement, len(a.Program))
	for i, element := range a.Program {
		program[i] = aaclc.ProgramElement{Pair: element.Pair, Tag: element.Tag}
	}
	return aaclc.NewProgramDecoder(a.SamplingFrequency, program)
}
