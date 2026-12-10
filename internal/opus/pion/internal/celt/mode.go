package celt

// Mode describes the static 48 kHz CELT mode from RFC 6716 Section 4.3.
type Mode struct {
	sampleRate            int
	shortBlockSampleCount int
	maxLM                 int
	bandEdges             []int16
}

var defaultMode = Mode{ //nolint:gochecknoglobals
	sampleRate:            sampleRate,
	shortBlockSampleCount: shortBlockSampleCount,
	maxLM:                 maxLM,
	bandEdges:             bandEdges[:],
}

// DefaultMode returns the static 48 kHz CELT mode used by Opus.
func DefaultMode() *Mode {
	return &defaultMode
}

// BandCount returns the number of CELT energy bands.
func (m *Mode) BandCount() int {
	return len(m.bandEdges) - 1
}

// LMForFrameSampleCount maps a sample count per channel to a CELT LM.
func (m *Mode) LMForFrameSampleCount(frameSampleCount int) (int, error) {
	for lm := 0; lm <= m.maxLM; lm++ {
		if frameSampleCount == m.shortBlockSampleCount<<lm {
			return lm, nil
		}
	}

	return 0, errInvalidFrameSize
}

// BandRangeForSampleRate returns the coded CELT band range for an Opus bandwidth sample rate.
// The end bands come from the RFC 6716 Section 4.3/Table 55 band stop frequencies.
func (m *Mode) BandRangeForSampleRate(sampleRate int) (startBand, endBand int, err error) {
	switch sampleRate {
	case 8000:
		return 0, 13, nil
	case 16000:
		return 0, 17, nil
	case 24000:
		return 0, 19, nil
	case 48000:
		return 0, m.BandCount(), nil
	default:
		return 0, 0, errInvalidSampleRate
	}
}

// HybridBandRange returns the CELT band range used by hybrid modes.
// RFC 6716 Section 4.3 leaves bands below band 17 to SILK in hybrid modes.
func (m *Mode) HybridBandRange(sampleRate int) (startBand, endBand int, err error) {
	_, endBand, err = m.BandRangeForSampleRate(sampleRate)
	if err != nil {
		return 0, 0, err
	}
	if endBand <= hybridStartBand {
		return 0, 0, errInvalidSampleRate
	}

	return hybridStartBand, endBand, nil
}
