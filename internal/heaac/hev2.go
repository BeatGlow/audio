// Adapted for BeatGlow from CloudBurrow. See UPSTREAM.md.

package heaac

// HE-AAC v1 and v2: the AudioSpecificConfig, raw access units, and running
// SBR (sbr.go) and PS (ps.go) after the core decoder. Written for
// CloudBurrow from ISO/IEC 14496-3 (#1739).

import (
	"errors"
	"fmt"
	"math"
	"math/rand"

	"github.com/BeatGlow/audio/internal/heaac/internal/bits"
	"github.com/BeatGlow/audio/internal/heaac/internal/tables"
)

// heState is the decoder's SBR and PS state.
type heState struct {
	sbrOn   bool // the AudioSpecificConfig declares SBR
	psOn    bool // the AudioSpecificConfig declares stereo over the mono core
	sbrRate int  // the SBR (output) rate

	// downsampled: the ASC sets the SBR rate to the core's, so SBR runs
	// at twice the core rate and a 32-band synthesis bank gives samples at
	// the core rate (downsampled SBR).
	downsampled bool
	sbrElems    []*sbrElement
	sbrHit      []bool // per element: this frame carried SBR data
}

// frameElement is one SCE or CPE of a raw_data_block.
type frameElement struct {
	first  int // its first channel
	stereo bool
	lfe    bool
	tag    int // element_instance_tag
}

// ASC is the part of an MPEG-4 AudioSpecificConfig (ISO/IEC 14496-3
// §1.6.2.1) the decoder uses.
type ASC struct {
	ObjectType             int // the core's audio object type (2 for AAC-LC)
	SamplingFrequencyIndex int
	SamplingFrequency      int
	ChannelConfiguration   int

	// SBR is 1 when signalled present, 0 when signalled absent, and -1
	// when the AudioSpecificConfig does not signal it.
	SBR int

	// PS likewise.
	PS int

	// ExtensionSamplingFrequency is the SBR rate when SBR is signalled.
	ExtensionSamplingFrequency int
	FrameLengthFlag            bool

	// program is channel configuration 0's program_config_element.
	program *programConfig
}

// AllowsImplicitPS reports whether an in-band PS extension can widen the core.
func (a *ASC) AllowsImplicitPS() bool {
	return a.SBR == 1 && a.PS < 0 && (a.ChannelConfiguration == 1 || a.program != nil && a.program.channels == 1)
}

// ParseASC parses an AudioSpecificConfig.
func ParseASC(asc []byte) (*ASC, error) {
	b := &bitr{r: bits.NewReader(asc)}
	objectType := func() int {
		t := b.u(5)
		if t == 31 {
			t = 32 + b.u(6)
		}
		return t
	}
	freq := func() (int, int) {
		i := b.u(4)
		if i == 15 {
			f := b.u(24)
			return i, f
		}
		f, _ := tables.SamplingFrequency(i)
		return i, f
	}
	a := &ASC{
		SBR: -1,
		PS:  -1,
	}
	a.ObjectType = objectType()
	a.SamplingFrequencyIndex, a.SamplingFrequency = freq()
	a.ChannelConfiguration = b.u(4)
	if a.ObjectType == 5 || a.ObjectType == 29 {
		a.SBR = 1
		if a.ObjectType == 29 {
			a.PS = 1
		}
		_, a.ExtensionSamplingFrequency = freq()
		a.ObjectType = objectType()
		if a.ObjectType == 22 {
			b.u(4)
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("aac: AudioSpecificConfig: %w", b.err)
	}
	if a.ObjectType != 2 {
		return a, unsupportedf("audio object type %d (AAC-LC, with SBR and PS, only)", a.ObjectType)
	}
	// GASpecificConfig
	a.FrameLengthFlag = b.u(1) == 1
	if b.u(1) == 1 { // dependsOnCoreCoder
		return a, unsupportedf("separate core coder")
	}
	b.u(1) // extensionFlag
	if a.ChannelConfiguration == 0 {
		// The program_config_element (#1651), byte-aligned from the
		// AudioSpecificConfig's start.
		if b.err != nil {
			return nil, fmt.Errorf("aac: AudioSpecificConfig: %w", b.err)
		}
		pc, err := parsePCE(b.r, true)
		if err != nil {
			return a, err
		}
		a.program = pc
	}
	// The backward-compatible SBR and PS signalling.
	if a.SBR == -1 && b.err == nil && b.r.Remaining() >= 16 {
		if b.u(11) == 0x2b7 {
			if ext := objectType(); ext == 5 {
				a.SBR = b.u(1)
				if a.SBR == 1 {
					_, a.ExtensionSamplingFrequency = freq()
					if b.err == nil && b.r.Remaining() >= 12 && b.u(11) == 0x548 {
						a.PS = b.u(1)
					}
				}
			}
		}
	}
	if b.err != nil {
		return a, fmt.Errorf("aac: AudioSpecificConfig: %w", b.err)
	}
	return a, nil
}

// NewDecoder configures raw access-unit decoding for AAC-LC and any
// explicitly signalled SBR and PS extension.
func NewDecoder(a *ASC) (*Decoder, error) {
	if a == nil || a.ObjectType != 2 {
		return nil, unsupportedf("an AAC-LC core is required")
	}
	if a.FrameLengthFlag {
		return nil, unsupportedf("960-sample frames")
	}
	d := &Decoder{noise: rand.New(rand.NewSource(1))}
	channels := a.ChannelConfiguration
	if a.program != nil {
		channels = a.program.channels
		d.pce = a.program
	}
	if a.ChannelConfiguration > 6 || a.program != nil && channels > 2 || a.PS == 1 && channels != 1 {
		return nil, unsupportedf("channel configuration %d with %d core channels", a.ChannelConfiguration, channels)
	}
	sfi, ok := tables.SamplingFrequencyIndex(a.SamplingFrequency)
	if !ok {
		return nil, unsupportedf("core sample rate %d Hz", a.SamplingFrequency)
	}
	if err := d.configureCore(sfi, channels); err != nil {
		return nil, err
	}
	if a.SBR != 1 {
		return d, nil
	}
	d.sbrOn = true
	d.psOn = a.PS == 1
	d.sbrRate = a.ExtensionSamplingFrequency
	switch {
	case d.sbrRate == d.sampleRate:
		d.downsampled = true
	case d.sbrRate != 2*d.sampleRate:
		return nil, unsupportedf("SBR at %d Hz over a %d Hz core", d.sbrRate, d.sampleRate)
	}
	return d, nil
}

var errInBandSBR = unsupportedf("HE-AAC/SBR extension (decode would drop the high band)")

// ProbeSBR locates a signalled SBR fill element without advancing PCM
// filterbank state. Use a separate decoder because core parsing can consume
// pseudorandom noise values.
func (d *Decoder) ProbeSBR(au []byte) (bool, error) {
	_, err := d.decodeFrame(au, false, true)
	if errors.Is(err, errInBandSBR) {
		return true, nil
	}
	return false, err
}

// DecodeAU decodes one raw access unit to interleaved samples, a full-scale
// 16-bit sample being 1.0.
func (d *Decoder) DecodeAU(au []byte) ([]float32, error) {
	chans, err := d.decodeFrame(au, false, false)
	if err != nil {
		return nil, err
	}
	n := len(chans)
	out := make([]float32, len(chans[0])*n)
	for c, pcm := range chans {
		for i, v := range pcm {
			sample := float32(v / 32768)
			if math.IsInf(float64(sample), 0) || math.IsNaN(float64(sample)) {
				return nil, fmt.Errorf("aac: non-finite PCM")
			}
			out[i*n+c] = sample
		}
	}
	return out, nil
}

// DecodeLCAU decodes one AAC-LC access unit to interleaved signed 16-bit PCM.
// It rejects in-band SBR and quantizes directly from the core filterbank's
// float64 samples, in signed-16 sample units.
func (d *Decoder) DecodeLCAU(au []byte) ([]int16, error) {
	if d.sbrOn {
		return nil, unsupportedf("SBR in AAC-LC decode")
	}
	chans, err := d.decodeFrame(au, true, false)
	if err != nil {
		return nil, err
	}
	n := len(chans)
	out := make([]int16, len(chans[0])*n)
	for c, pcm := range chans {
		for i, v := range pcm {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("aac: non-finite PCM")
			}
			out[i*n+c] = clampInt16(v)
		}
	}
	return out, nil
}

// clampInt16 preserves the original arabian9ts AAC-LC quantization.
func clampInt16(v float64) int16 {
	switch {
	case v >= 32767:
		return 32767
	case v <= -32768:
		return -32768
	case v >= 0:
		return int16(v + 0.5)
	default:
		return int16(v - 0.5)
	}
}

// OutputSampleRate is the rate of the decoded samples: the SBR rate when
// SBR is decoded.
func (d *Decoder) OutputSampleRate() int {
	if d.sbrOn {
		return d.sbrRate
	}
	return d.sampleRate
}

// OutputChannels is the number of decoded channels, including the second
// channel produced by parametric stereo when signalled.
func (d *Decoder) OutputChannels() int {
	if d.psOn {
		return 2
	}
	return d.channels
}

// readSBR decodes an SBR extension payload for the last element.
func (d *Decoder) readSBR(r *bits.BitReader, elems []frameElement, crc bool, payloadBits int) error {
	i := len(elems) - 1
	for len(d.sbrElems) <= i {
		d.sbrElems = append(d.sbrElems, nil)
		d.sbrHit = append(d.sbrHit, false)
	}
	e := d.sbrElems[i]
	if e == nil || e.stereo != elems[i].stereo {
		e = newSBRElement(d.sbrTableRate(), elems[i].stereo)
		d.sbrElems[i] = e
	}
	if err := e.parseExtension(r, crc, payloadBits); err != nil {
		return err
	}
	d.sbrHit[i] = true
	return nil
}

// sbrTableRate is the rate SBR's frequency tables are for: twice the
// core's, downsampled or not.
func (d *Decoder) sbrTableRate() int { return 2 * d.sampleRate }

// synth runs a channel's synthesis bank: 64 bands to 2048 samples, or, for
// downsampled SBR, 32 bands to 1024.
func (d *Decoder) synth(c *sbrChannel, x *[sbrSlots][64]complex128) []float64 {
	if d.downsampled {
		o := make([]float64, SamplesPerFrame)
		c.synthesis32(x, o)
		return o
	}
	o := make([]float64, 2*SamplesPerFrame)
	c.synthesis(x, o)
	return o
}

// applySBR runs SBR and PS over a frame's channels.
func (d *Decoder) applySBR(pcm [][]float64, elems []frameElement) [][]float64 {
	if !d.sbrOn {
		return pcm
	}
	var out [][]float64
	for i, el := range elems {
		for len(d.sbrElems) <= i {
			d.sbrElems = append(d.sbrElems, nil)
			d.sbrHit = append(d.sbrHit, false)
		}
		e := d.sbrElems[i]
		if e == nil {
			e = newSBRElement(d.sbrTableRate(), el.stereo)
			d.sbrElems[i] = e
		}
		hit := d.sbrHit[i]
		d.sbrHit[i] = false
		if el.stereo {
			for c := range 2 {
				x := e.process(c, pcm[el.first+c], hit)
				out = append(out, d.synth(&e.ch[c], x))
			}
			continue
		}
		x := e.process(0, pcm[el.first], hit)
		var l, r []float64
		if d.psOn && e.ps != nil {
			xl, xr := e.ps.apply(x, e.ch[0].ahead(), hit && e.psHit)
			l = d.synth(&e.ch[0], xl)
			r = d.synth(&e.ch[1], xr)
		} else {
			l = d.synth(&e.ch[0], x)
			r = l
		}
		out = append(out, l)
		if d.psOn {
			out = append(out, r)
		}
	}
	return out
}
