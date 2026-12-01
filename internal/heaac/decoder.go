package heaac

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/config"
	"github.com/BeatGlow/audio/internal/aaclc"
)

const SamplesPerFrame = aaclc.SamplesPerFrame

const (
	extensionSBR    = 13
	extensionSBRCRC = 14
)

// Decoder reconstructs HE-AAC from the AAC-LC core and its fill elements.
type Decoder struct {
	core               *aaclc.Decoder
	format             audio.Format
	frames             int
	stereoPS           bool
	stereoHistorySplit bool
	elements           []heElement
	synthesisDelay     []float64
	synthesisHead      []int
	pcm                [][2 * SamplesPerFrame]float32
	out                audio.Buffer[float32]
}

type heElement struct {
	group          aaclc.ChannelElement
	reconstruction *sbrElement
}

func unsupportedf(format string, args ...any) error {
	return fmt.Errorf("%w: AAC: %s", errors.ErrUnsupported, fmt.Sprintf(format, args...))
}

// NewDecoder configures packet decoding for an AAC-LC core with optional
// spectral band replication and parametric stereo.
func NewDecoder(a *config.ASC) (*Decoder, error) {
	core, err := NewCoreDecoder(a)
	if err != nil {
		return nil, err
	}
	return NewDecoderWithCore(a, core)
}

// NewDecoderWithCore uses the AAC-LC decoder built by NewCoreDecoder.
// The core can have probed extension data before its first decode.
func NewDecoderWithCore(a *config.ASC, core *aaclc.Decoder) (*Decoder, error) {
	d := &Decoder{core: core, format: core.PCMFormat(), frames: SamplesPerFrame}
	if a.SBR != 1 {
		return d, nil
	}
	isMono := len(d.format.Layout) == 1
	if a.PS == 1 && !isMono {
		return nil, unsupportedf("parametric stereo requires a mono AAC core")
	}
	tableRate := 2 * a.SamplingFrequency
	switch a.ExtensionSamplingFrequency {
	case tableRate:
		d.frames *= 2
	case a.SamplingFrequency:
		// Downsampled SBR uses only the low 32 synthesis bands.
	default:
		return nil, unsupportedf("SBR at %d Hz over a %d Hz core", a.ExtensionSamplingFrequency,
			a.SamplingFrequency)
	}
	d.format.RateHz = a.ExtensionSamplingFrequency
	d.stereoPS = a.PS == 1
	if d.stereoPS {
		d.format.Layout = audio.Layout{audio.FrontLeft, audio.FrontRight}
	}
	sbrScratch := new(sbrHighBand)
	for _, group := range core.ChannelElements() {
		d.elements = append(d.elements, heElement{
			group:          group,
			reconstruction: newSBRElement(tableRate, group.Channels, sbrScratch),
		})
	}
	d.pcm = make([][2 * SamplesPerFrame]float32, len(d.format.Layout))
	d.out = make(audio.Buffer[float32], len(d.format.Layout))
	d.synthesisDelay = make([]float64, len(d.out)*2*qmfHistoryBlocks*d.frames/sbrSlots)
	d.synthesisHead = make([]int, len(d.out))
	return d, nil
}

// PCMFormat reports the presentation sample rate and channel order.
func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

// OutputChannels reports the number of decoded PCM channels.
func (d *Decoder) OutputChannels() int { return len(d.format.Layout) }

// Decode converts one access unit to planar full-scale PCM. Its output is
// valid until the next decode.
func (d *Decoder) Decode(au []byte) (audio.Buffer[float32], error) {
	core, err := d.core.Decode(au)
	if err != nil || len(d.elements) == 0 {
		return core, err
	}

	var hits [6]bool
	for _, fill := range d.core.Extensions() {
		extension := fill.Data[0] >> 4
		if extension != extensionSBR && extension != extensionSBRCRC {
			continue
		}
		for i, element := range d.elements {
			if element.group.LFE || element.group.FirstChannel != fill.FirstChannel ||
				element.group.Channels != fill.Channels {
				continue
			}
			if hits[i] {
				return nil, fmt.Errorf("%w: duplicate SBR payload", errSBR)
			}
			payload := config.NewBitWindow(fill.Data)
			_, _ = payload.ReadBits(4)
			if err := element.reconstruction.parseExtension(payload, extension == extensionSBRCRC); err != nil {
				return nil, err
			}
			hits[i] = true
			break
		}
	}

	// The synthesis paths consume this grid before the next channel.
	var subbands [sbrSlots][64]complex128
	for i, element := range d.elements {
		e := element.reconstruction
		for ch := range element.group.Channels {
			plane := element.group.FirstChannel + ch
			var signed [SamplesPerFrame]float64
			for i, sample := range core[plane] {
				signed[i] = float64(sample) * 32768
			}
			e.process(&subbands, ch, signed[:], hits[i])
			if d.stereoPS {
				left, right := &subbands, &subbands
				if e.ps != nil {
					var stereo [2][sbrSlots][64]complex128
					left, right = e.ps.apply(
						&stereo, &subbands, e.ch[0].ahead(), hits[i] && e.psHit, e.ch[0].previousEnd,
					)
				}
				d.synthesizePS(left, right)
			} else {
				d.synthesize(plane, &subbands)
			}
		}
	}
	for _, plane := range d.out {
		for _, v := range plane {
			if math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
				return nil, errors.New("AAC: non-finite PCM")
			}
		}
	}
	return d.out, nil
}

func (d *Decoder) synthesizePS(left, right *[sbrSlots][64]complex128) {
	distinct := left != right
	if distinct && !d.stereoHistorySplit {
		// During dual-mono output only the left history was advanced.
		copy(d.synthesisHistory(1), d.synthesisHistory(0))
		d.synthesisHead[1] = d.synthesisHead[0]
	}
	d.synthesize(0, left)
	if distinct || d.stereoHistorySplit {
		d.synthesize(1, right)
	} else {
		d.out[1] = d.pcm[1][:d.frames]
		copy(d.out[1], d.out[0])
	}
	// A frame has more slots than the QMF delay retains, so a complete
	// dual-mono frame makes the histories equal again.
	d.stereoHistorySplit = distinct
}

func (d *Decoder) synthesisHistory(plane int) []float64 {
	size := 2 * qmfHistoryBlocks * d.frames / sbrSlots
	return d.synthesisDelay[plane*size : (plane+1)*size]
}

func (d *Decoder) synthesize(plane int, x *[sbrSlots][64]complex128) {
	bands := d.frames / sbrSlots
	d.out[plane] = d.pcm[plane][:d.frames]
	d.synthesisHead[plane] = synthesizeQMF(
		x, d.out[plane], d.synthesisHistory(plane), bands, d.synthesisHead[plane],
	)
}
