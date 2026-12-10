package synth

import (
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/opl"
)

// OPL is a register-driven instrument on an emulated Yamaha OPL
// chip. A voice represents one chip. A stereo voice carries the chip's left
// and right sides, which differ only on the YMF262 in OPL3 mode; a mono
// voice carries their average (C: a mono output keeps both sides of a
// panned YMF262 channel).
type OPL[T audio.Sample] struct {
	// Variant selects the emulated chip, for example opl.YM3812 (OPL2).
	Variant opl.Variant
}

// OPLWrite writes a chip register on the voice's output-frame timeline.
// Address 0x100 to 0x1ff selects register array 1 of the YMF262.
type OPLWrite struct {
	Address uint16
	Value   uint8
}

func (OPLWrite) voiceControl() {}

// NewVoice creates a chip using the requested output rate. Trigger starts its
// clock and sets the output gain. Pitch and key state come from OPLWrite.
func (o OPL[T]) NewVoice(format audio.Format) (Voice[T], error) {
	if !o.Variant.Valid() {
		return nil, unsupportedf("unsupported OPL chip %v", o.Variant)
	}
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	left, err := frontLeftChannel(format.Layout)
	if err != nil {
		return nil, err
	}
	half, offset := pcmLevels(format.Encoding)
	return &oplVoice[T]{
		format: format.Clone(),
		chip:   opl.NewOutput(o.Variant, format.RateHz),
		left:   left,
		half:   half,
		offset: offset,
	}, nil
}

type oplVoice[T audio.Sample] struct {
	format             audio.Format
	chip               *opl.Output
	left               int // plane of the left side in a stereo layout
	timeline           voiceTimeline
	half, offset, gain float64
	active             bool
}

func (v *oplVoice[T]) PCMFormat() audio.Format { return v.format.Clone() }

func (v *oplVoice[T]) Active() bool { return v.active }

var errOPLGain = invalidf("OPL gain must be in [0, 1]")

func (v *oplVoice[T]) Schedule(event VoiceEvent) error {
	if err := v.timeline.validateFrame(event.Frame); err != nil {
		return err
	}
	switch c := event.Control.(type) {
	case Trigger:
		if c.Pitch != (Pitch{}) || c.OffsetSourceFrame != 0 {
			return invalidf("OPL trigger requires register-controlled pitch and zero source offset")
		}
		if !(c.Gain >= 0 && c.Gain <= 1) {
			return errOPLGain
		}
	case SetGain:
		if !(c.Gain >= 0 && c.Gain <= 1) {
			return errOPLGain
		}
	case Cut, OPLWrite:
	default:
		return unsupportedf("unsupported OPL voice control %T", event.Control)
	}
	v.timeline.enqueue(event)
	return nil
}

func (v *oplVoice[T]) apply(control Control) {
	switch c := control.(type) {
	case Trigger:
		v.gain, v.active = c.Gain, true
	case Cut:
		v.active = false
	case SetGain:
		v.gain = c.Gain
	case OPLWrite:
		v.chip.Write(c.Address, c.Value)
	}
}

func (v *oplVoice[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(v.format.Layout) {
		return 0, fmt.Errorf("synth: %w: OPL buffer has wrong channel count", audio.ErrFormat)
	}
	frames := dst.Frames()
	if err := v.timeline.validateRead(frames); err != nil {
		return 0, err
	}
	for written := 0; written < frames; {
		v.timeline.applyControls(v.apply)
		block := v.timeline.blockSize(frames - written)
		for i := written; i < written+block; i++ {
			left, right := 0.0, 0.0
			if v.active {
				l, r := v.chip.RenderFrame()
				left, right = float64(l)*v.gain, float64(r)*v.gain
			}
			if len(dst) == 1 {
				left = (left + right) / 2
			}
			if v.half != 0 {
				left = roundIntegerPCM(v.half*left, v.half, v.offset)
				right = roundIntegerPCM(v.half*right, v.half, v.offset)
			}
			if len(dst) == 1 {
				dst[0][i] = T(left)
				continue
			}
			dst[v.left][i] = T(left)
			dst[1-v.left][i] = T(right)
		}
		written += block
		v.timeline.frame += int64(block)
	}
	return frames, nil
}
