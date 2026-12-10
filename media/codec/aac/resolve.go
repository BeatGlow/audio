package aac

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
)

// ResolveConfig makes implicit SBR signalling explicit. An AudioSpecificConfig
// can leave SBR out and carry it only in the access units, so the decoder
// cannot know its output rate when it opens. ResolveConfig looks for an SBR
// extension in the first packets, up to 16, and returns the configuration
// with hierarchical SBR signalling added, using double the core rate or the
// core rate itself above 48 kHz, as ISO/IEC 14496-3 section 1.6.5.3 allows. A
// mono core then decodes to two channels, as a PS stream would.
//
// It returns asc unchanged when the configuration already signals SBR or the
// packets show none. A container that holds raw access units in a file, such
// as MP4, calls it with the first packets before it describes the stream.
func ResolveConfig(asc []byte, packets [][]byte) ([]byte, error) {
	cfg, err := mpeg4audio.ParseASC(asc)
	if err != nil {
		return asc, fmt.Errorf("media: aac: %w", formatError(err))
	}
	if cfg.SBR >= 0 || len(packets) == 0 {
		return asc, nil
	}
	resolved, err := heaac.ResolveSBR(cfg, packets)
	switch {
	case errors.Is(err, heaac.ErrProgramSBR):
		return asc, fmt.Errorf("media: aac: %w: implicit SBR with a program configuration", errors.ErrUnsupported)
	case err != nil:
		return asc, fmt.Errorf("media: aac: %w", formatError(err))
	case resolved == nil:
		return asc, nil
	}
	return resolved, nil
}
