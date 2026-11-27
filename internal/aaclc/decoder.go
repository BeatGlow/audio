// Package aaclc decodes 5.1 AAC-LC access units (channel configuration 6).
package aaclc

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Syntactic element types (ISO 14496-3 Table 4.85).
const (
	elSCE = 0
	elCPE = 1
	elCCE = 2
	elLFE = 3
	elDSE = 4
	elPCE = 5
	elFIL = 6
	elEND = 7
)

const (
	maxWindowGroups = 8
	maxSFBCount     = 64
	sfOffset        = 100 // scalefactor gain offset (2^0.25 steps)
)

// icsInfo is the per-channel window and grouping description.
type icsInfo struct {
	windowSequence  int
	windowShape     int
	maxSfb          int
	numWindows      int
	numWindowGroups int
	windowGroupLen  [maxWindowGroups]int
	swb             []uint16 // scalefactor-band offsets for this window type
	numSwb          int
}

// channelData holds one channel's parsed ICS and decoded spectrum.
type channelData struct {
	info       icsInfo
	globalGain int
	sfbCb      [maxWindowGroups][maxSFBCount]uint8
	sf         [maxWindowGroups][maxSFBCount]int
	spec       [1024]float64
	tns        tnsInfo
	hasTNS     bool
	hasPulse   bool
	pulse      pulseInfo
}

const (
	channels       = 6
	frameLength    = 1024
	maxPacketBytes = 8191
)

// Decoder keeps filterbank history for one 5.1 AAC-LC stream. Its planar
// output is borrowed until the next Decode call.
type Decoder struct {
	rate     int
	rateIdx  int
	ch       [2]channelData
	overlap  [channels][frameLength]float64
	prevWin  [channels]int
	pnsState uint32
	samples  [channels][frameLength]float32
	planes   [channels][]float32
	terminal error
}

// NewDecoder configures the sample rate of a channel-configuration 6 stream.
func NewDecoder(rate int) (*Decoder, error) {
	idx := samplingIndex(rate)
	if idx < 0 || idx >= len(swbOffsetLong) {
		return nil, fmt.Errorf("%w: no AAC-LC band table for %d Hz", errors.ErrUnsupported, rate)
	}
	return &Decoder{rate: rate, rateIdx: idx, pnsState: 0x1f2e3d4c}, nil
}

// PCMFormat returns the native float PCM format.
func (d *Decoder) PCMFormat() pcmformat.Format {
	return pcmformat.Format{
		RateHz: d.rate,
		Layout: pcmformat.ChannelLayout{
			pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter, pcmformat.LFE,
			pcmformat.BackLeft, pcmformat.BackRight,
		},
		Encoding: pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32},
	}
}

// ISO 14496-3 Table 1.19 codes center, the front pair, the back pair, then LFE.
var codedSlots = [channels]int{2, 0, 1, 4, 5, 3}
var codedElements = [channels]uint32{elSCE, elCPE, elCPE, elCPE, elCPE, elLFE}

// Decode decodes one raw access unit containing one AAC-LC frame.
func (d *Decoder) Decode(packet []byte) (codecpcm.Block, error) {
	if d.terminal != nil {
		return codecpcm.Block{}, d.terminal
	}
	if err := d.decode(packet); err != nil {
		d.terminal = err
		return codecpcm.Block{}, err
	}
	for ch := range d.samples {
		for _, sample := range d.samples[ch] {
			if math.IsNaN(float64(sample)) || math.IsInf(float64(sample), 0) {
				d.terminal = malformed("non-finite PCM")
				return codecpcm.Block{}, d.terminal
			}
		}
		d.planes[ch] = d.samples[ch][:]
	}
	return codecpcm.Block{Float32: d.planes[:]}, nil
}

func (d *Decoder) decode(packet []byte) error {
	if len(packet) == 0 || len(packet) > maxPacketBytes {
		return malformed("invalid access unit length %d", len(packet))
	}
	r := newBitReader(packet)
	next := 0
	for r.left() >= 3 {
		tag := r.read(3)
		switch tag {
		case elSCE, elLFE:
			if next >= channels || codedElements[next] != tag {
				return malformed("unexpected element %d at channel position %d", tag, next)
			}
			r.read(4) // element_instance_tag
			cd := &d.ch[0]
			if err := d.decodeChannelData(r, cd, false); err != nil {
				return err
			}
			d.dequant(cd)
			d.applyPNS(cd)
			d.finishChannel(cd, codedSlots[next])
			next++
		case elCPE:
			if next+1 >= channels || codedElements[next] != tag || codedElements[next+1] != tag {
				return malformed("unexpected channel pair at position %d", next)
			}
			r.read(4) // element_instance_tag
			if err := d.decodePair(r, codedSlots[next], codedSlots[next+1]); err != nil {
				return err
			}
			next += 2
		case elDSE:
			skipDSE(r)
		case elPCE:
			skipPCE(r)
		case elFIL:
			skipFIL(r)
		case elEND:
			r.byteAlign()
			if next != channels || r.overrun() {
				return malformed("incomplete 5.1 access unit")
			}
			return nil
		case elCCE:
			return fmt.Errorf("%w: AAC coupling channel element", errors.ErrUnsupported)
		}
		if r.overrun() {
			return malformed("access unit overruns packet")
		}
	}
	return malformed("access unit is missing its end element")
}

func malformed(format string, args ...any) error {
	return fmt.Errorf("AAC-LC: "+format, args...)
}

// decodePair decodes a channel-pair element, applying the shared window and
// M/S stereo before the per-channel filterbank. leftCh and rightCh are the
// output channels the pair's two members land in, which need not be
// adjacent.
func (d *Decoder) decodePair(r *bitReader, leftCh, rightCh int) error {
	common := r.bit() != 0
	var shared icsInfo
	msMask := 0
	var msUsed [maxWindowGroups][maxSFBCount]bool
	if common {
		if !d.parseICSInfo(r, &shared) {
			return malformed("bad shared ics_info")
		}
		msMask = int(r.read(2))
		if msMask == 3 {
			return malformed("reserved mid/side mode")
		}
		if msMask == 1 {
			for g := 0; g < shared.numWindowGroups; g++ {
				for sfb := 0; sfb < shared.maxSfb; sfb++ {
					msUsed[g][sfb] = r.bit() != 0
				}
			}
		}
	}
	left, right := &d.ch[0], &d.ch[1]
	if common {
		left.info = shared
		right.info = shared
	}
	if err := d.decodeChannelData(r, left, common); err != nil {
		return err
	}
	if err := d.decodeChannelData(r, right, common); err != nil {
		return err
	}
	d.dequant(left)
	d.dequant(right)
	// PNS fills noise bands before the stereo tools so intensity, which
	// copies the left channel, sees the filled spectrum (ISO 14496-3 order:
	// dequant, PNS, M/S, intensity). M/S and intensity both skip PNS bands.
	d.applyPNS(left)
	d.applyPNS(right)
	if common && msMask != 0 {
		applyMS(left, right, msMask, &msUsed)
	}
	applyIntensity(left, right, msMask, &msUsed)
	d.finishChannel(left, leftCh)
	d.finishChannel(right, rightCh)
	return nil
}
