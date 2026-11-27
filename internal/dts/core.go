package dts

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	speakerC   = 1 << 0
	speakerL   = 1 << 1
	speakerR   = 1 << 2
	speakerLS  = 1 << 3
	speakerRS  = 1 << 4
	speakerLFE = 1 << 5
	speakerCS  = 1 << 6
	speakerLSR = 1 << 7
	speakerRSR = 1 << 8
	speakerLSS = 1 << 9
	speakerRSS = 1 << 10
)

// ETSI TS 102 114 tables 5-4 and 5-5.
var coreLayouts = [...]uint32{
	speakerC, 0, speakerL | speakerR, speakerL | speakerR, speakerL | speakerR,
	speakerL | speakerR | speakerC, speakerL | speakerR | speakerCS,
	speakerL | speakerR | speakerC | speakerCS, speakerL | speakerR | speakerLS | speakerRS,
	speakerL | speakerR | speakerC | speakerLS | speakerRS,
}

var coreSampleRates = [16]int{
	0, 8000, 16000, 32000, 0, 0, 11025, 22050,
	44100, 0, 0, 12000, 24000, 48000, 0, 0,
}

// parseCore walks the primary frame header from table 5-1. The caller
// has already distinguished the standalone or ExSS Core sync word.
func parseCore(data []byte) (Frame, int, error) {
	if len(data) < 8 {
		return Frame{}, 0, io.ErrUnexpectedEOF
	}
	r := bitsIn(data[:min(len(data), 16)])
	r.skip(32)
	normal := r.flag()
	short := int(r.read(5))
	crc := r.flag()
	blocks := int(r.read(7)) + 1
	size := int(r.read(14)) + 1
	mode := int(r.read(6))
	rate := coreSampleRates[r.read(4)]
	r.skip(10) // Rate, fixed bit, DYNF, TIMEF, AUXF, HDCD.
	extensionID, extension := r.read(3), r.flag()
	r.skip(1) // ASPF.
	lfe := r.read(2)
	r.skip(1)
	if crc {
		r.skip(16)
	}
	r.skip(7)
	depth := [...]int{16, 16, 20, 20, 0, 24, 24, 0}[r.read(3)]
	if r.err != nil {
		return Frame{}, 0, r.err
	}
	if size < 96 || blocks < 6 || normal != (short == 31) || rate == 0 || lfe == 3 || depth == 0 {
		return Frame{}, 0, fmt.Errorf("%w: Core header", ErrInvalid)
	}
	if size > len(data) {
		return Frame{}, 0, io.ErrUnexpectedEOF
	}
	if mode >= len(coreLayouts) {
		return Frame{}, 0, fmt.Errorf("%w: Core channel arrangement %d", ErrUnsupported, mode)
	}
	samples := blocks * 32
	if !normal {
		samples -= short + 1
	}
	mask := coreLayouts[mode]
	if lfe != 0 {
		mask |= speakerLFE
	}
	var xch int
	var err error
	if extension && extensionID == 0 {
		if mode != 9 || lfe == 0 {
			return Frame{}, 0, fmt.Errorf("%w: XCh requires a 5.1 Core", ErrUnsupported)
		}
		xch, err = findCoreXCh(data[:size])
		if err != nil {
			return Frame{}, 0, err
		}
		mask |= speakerCS
	}
	layout, err := layoutFromMask(mask)
	if mode == 1 {
		// Label dual-mono channels independently of front speakers.
		layout, err = pcmformat.ChannelLayout{"A", "B"}, nil
		if lfe != 0 {
			layout = append(layout, pcmformat.LFE)
		}
	}
	if err != nil {
		return Frame{}, 0, err
	}
	return Frame{Core: data[:size:size], Fmt: pcmFormat(rate, depth, layout), Samples: samples, coreXCh: xch}, size, nil
}

func pcmFormat(rate, depth int, layout pcmformat.ChannelLayout) pcmformat.Format {
	return pcmformat.Format{RateHz: rate, Encoding: pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: depth}, Layout: layout}
}

// Table 6-22 assigns the individual speaker masks. BeatGlow's PCM order is
// independent of the bitstream's placement of speakers into channel sets.
var speakerPositions = [...]struct {
	mask  uint32
	label pcmformat.Channel
}{
	{speakerL, pcmformat.FrontLeft},
	{speakerR, pcmformat.FrontRight},
	{speakerC, pcmformat.FrontCenter},
	{speakerLFE, pcmformat.LFE},
	{speakerLSR, pcmformat.BackLeft},
	{speakerRSR, pcmformat.BackRight},
	{speakerCS, pcmformat.BackCenter},
	{speakerLS | speakerLSS, pcmformat.SideLeft},
	{speakerRS | speakerRSS, pcmformat.SideRight},
}

func layoutFromMask(mask uint32) (pcmformat.ChannelLayout, error) {
	if mask == speakerC {
		return pcmformat.ChannelLayout{pcmformat.Mono}, nil
	}
	if mask == 0 || mask&^uint32(0x7ff) != 0 || mask&speakerLS != 0 && mask&speakerLSS != 0 ||
		mask&speakerRS != 0 && mask&speakerRSS != 0 {
		return nil, fmt.Errorf("%w: speaker mask %#x", ErrUnsupported, mask)
	}
	layout := make(pcmformat.ChannelLayout, 0, len(speakerPositions))
	for _, speaker := range speakerPositions {
		if mask&speaker.mask != 0 {
			layout = append(layout, speaker.label)
		}
	}
	return layout, nil
}
