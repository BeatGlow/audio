package heaac

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aaclc"
)

const SamplesPerFrame = aaclc.SamplesPerFrame

const (
	extensionSBR    = 13
	extensionSBRCRC = 14
)

// Decoder reconstructs HE-AAC from the AAC-LC core and its fill elements.
type Decoder struct {
	core     *aaclc.Decoder
	format   audio.Format
	frames   int
	stereoPS bool
	elements []heElement
	pcm      [][2 * SamplesPerFrame]float32
	out      audio.Buffer[float32]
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
func NewDecoder(a *ASC) (*Decoder, error) {
	core, err := a.NewCoreDecoder()
	if err != nil {
		return nil, err
	}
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
	for _, group := range core.ChannelElements() {
		d.elements = append(d.elements, heElement{
			group:          group,
			reconstruction: newSBRElement(tableRate, group.Channels == 2),
		})
	}
	d.pcm = make([][2 * SamplesPerFrame]float32, len(d.format.Layout))
	d.out = make(audio.Buffer[float32], len(d.format.Layout))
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
			payload := newExtensionBits(fill.Data)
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
				d.synthesize(0, &e.ch[0], left)
				d.synthesize(1, &e.ch[1], right)
			} else {
				d.synthesize(plane, &e.ch[ch], &subbands)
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

func (d *Decoder) synthesize(plane int, state *sbrChannel, x *[sbrSlots][64]complex128) {
	var scaled [2 * SamplesPerFrame]float64
	if d.frames == SamplesPerFrame {
		state.synthesis32(x, scaled[:d.frames])
	} else {
		state.synthesis(x, scaled[:])
	}
	d.out[plane] = d.pcm[plane][:d.frames]
	for i := range d.out[plane] {
		d.out[plane][i] = float32(scaled[i] / 32768)
	}
}
