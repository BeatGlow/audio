package heaac

import (
	"errors"

	"github.com/BeatGlow/audio/internal/mpeg4audio"
)

// ProbePackets bounds the lead-in that ResolveSBR examines.
const ProbePackets = 16

// ErrProgramSBR reports implicit SBR in a stream with a program configuration.
var ErrProgramSBR = errors.New("implicit SBR with a program configuration")

// ResolveSBR looks for an in-band SBR extension in the first access units of a
// stream whose AudioSpecificConfig leaves SBR unspecified. It returns the
// configuration with hierarchical SBR signalling added, which names double the
// core rate, or the core rate itself above 48 kHz, as ISO/IEC 14496-3 section
// 1.6.5.3 allows. It returns nil when the packets show no SBR. An error reports
// a configuration the decoder cannot open, or ErrProgramSBR.
func ResolveSBR(cfg *mpeg4audio.ASC, packets [][]byte) ([]byte, error) {
	core, err := NewCoreDecoder(cfg)
	if err != nil {
		return nil, err
	}
	for _, packet := range packets[:min(ProbePackets, len(packets))] {
		present, err := core.ProbeSBR(packet)
		if present {
			if cfg.ChannelConfiguration == 0 {
				return nil, ErrProgramSBR
			}
			ext := 2 * cfg.SamplingFrequency
			if ext > 48000 {
				ext = cfg.SamplingFrequency
			}
			return mpeg4audio.HierarchicalSBR(cfg, ext), nil
		}
		if err != nil {
			break // The decoder reports the corrupt packet.
		}
	}
	return nil, nil
}
