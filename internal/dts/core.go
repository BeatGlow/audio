package dts

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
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
	r.Skip(32)
	normal := r.Flag()
	short := int(r.Read(5))
	crc := r.Flag()
	blocks := int(r.Read(7)) + 1
	size := int(r.Read(14)) + 1
	mode := int(r.Read(6))
	rate := coreSampleRates[r.Read(4)]
	r.Skip(10) // Rate, fixed bit, DYNF, TIMEF, AUXF, HDCD.
	extensionID, extension := r.Read(3), r.Flag()
	r.Skip(1) // ASPF.
	lfe := r.Read(2)
	r.Skip(1)
	if crc {
		r.Skip(16)
	}
	r.Skip(7)
	depth := [...]int{16, 16, 20, 20, 0, 24, 24, 0}[r.Read(3)]
	if r.Err != nil {
		return Frame{}, 0, r.Err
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
		layout, err = audio.Layout{
			"A",
			"B",
		}, nil
		if lfe != 0 {
			layout = append(layout, audio.Subwoofer)
		}
	}
	if err != nil {
		return Frame{}, 0, err
	}
	return Frame{
		Core:    data[:size:size],
		Fmt:     pcmFormat(rate, depth, layout),
		Samples: samples,
		coreXCh: xch,
	}, size, nil
}

func pcmFormat(rate, depth int, layout audio.Layout) audio.Format {
	return audio.Format{
		RateHz: rate,
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: depth,
		},
		Layout: layout,
	}
}

// Table 6-22 assigns the individual speaker masks. BeatGlow's PCM order is
// independent of the bitstream's placement of speakers into channel sets.
var speakerPositions = [...]struct {
	mask  uint32
	label audio.Channel
}{
	{
		speakerL,
		audio.FrontLeft,
	},
	{
		speakerR,
		audio.FrontRight,
	},
	{
		speakerC,
		audio.FrontCenter,
	},
	{
		speakerLFE,
		audio.Subwoofer,
	},
	{
		speakerLSR,
		audio.BackLeft,
	},
	{
		speakerRSR,
		audio.BackRight,
	},
	{
		speakerCS,
		audio.BackCenter,
	},
	{
		speakerLS | speakerLSS,
		audio.SideLeft,
	},
	{
		speakerRS | speakerRSS,
		audio.SideRight,
	},
}

func layoutFromMask(mask uint32) (audio.Layout, error) {
	if mask == speakerC {
		return audio.Layout{audio.Mono}, nil
	}
	if mask == 0 || mask&^uint32(0x7ff) != 0 || mask&speakerLS != 0 && mask&speakerLSS != 0 ||
		mask&speakerRS != 0 && mask&speakerRSS != 0 {
		return nil, fmt.Errorf("%w: speaker mask %#x", ErrUnsupported, mask)
	}
	layout := make(audio.Layout, 0, len(speakerPositions))
	for _, speaker := range speakerPositions {
		if mask&speaker.mask != 0 {
			layout = append(layout, speaker.label)
		}
	}
	return layout, nil
}
