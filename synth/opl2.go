package synth

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/pcm"
	"github.com/BeatGlow/audio/synth/internal/opl2"
)

// OPL2 is a register-driven, nine-channel melodic OPL2 instrument.
// A voice represents one chip and duplicates its mono output in stereo.
type OPL2[T audio.Sample] struct{}

// OPLWrite writes a chip register on the voice's output-frame timeline.
type OPLWrite struct {
	Address, Value uint8
}

func (OPLWrite) voiceControl() {}

// NewVoice creates a chip using the requested output rate. Trigger starts its
// clock and sets the output gain. Pitch and key state come from OPLWrite.
func (OPL2[T]) NewVoice(format pcm.Format) (Voice[T], error) {
	if err := pcm.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if _, err := frontLeftChannel(format.Layout); err != nil {
		return nil, err
	}
	half, offset := pcmLevels(format.Encoding)
	return &oplVoice[T]{format: format.Clone(), chip: opl2.NewOutput(format.RateHz), half: half, offset: offset}, nil
}

type oplVoice[T audio.Sample] struct {
	format             pcm.Format
	chip               opl2.Output
	timeline           voiceTimeline
	half, offset, gain float64
	active             bool
}

func (v *oplVoice[T]) PCMFormat() pcm.Format { return v.format.Clone() }

func (v *oplVoice[T]) Active() bool { return v.active }

func (v *oplVoice[T]) Schedule(event VoiceEvent) error {
	if err := v.timeline.validateFrame(event.Frame); err != nil {
		return err
	}
	switch c := event.Control.(type) {
	case Trigger:
		if c.Pitch != (Pitch{}) || c.OffsetSourceFrame != 0 {
			return errors.New("OPL2 trigger requires register-controlled pitch and zero source offset")
		}
		if !(c.Gain >= 0 && c.Gain <= 1) {
			return errors.New("OPL2 gain must be in [0, 1]")
		}
	case SetGain:
		if !(c.Gain >= 0 && c.Gain <= 1) {
			return errors.New("OPL2 gain must be in [0, 1]")
		}
	case Cut, OPLWrite:
	default:
		return fmt.Errorf("unsupported OPL2 voice control %T", event.Control)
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

func (v *oplVoice[T]) ReadFrames(dst pcm.Buffer[T]) (int, error) {
	if dst.Channels() != len(v.format.Layout) {
		return 0, fmt.Errorf("%w: OPL2 buffer has wrong channel count", pcm.ErrFormat)
	}
	frames := dst.Samples()
	if err := v.timeline.validateRead(frames); err != nil {
		return 0, err
	}
	for written := 0; written < frames; {
		v.timeline.applyControls(v.apply)
		block := v.timeline.blockSize(frames - written)
		for i := written; i < written+block; i++ {
			value := 0.0
			if v.active {
				value = float64(v.chip.RenderSample()) * v.gain
			}
			if v.half != 0 {
				value = roundIntegerPCM(v.half*value, v.half, v.offset)
			}
			for _, plane := range dst {
				plane[i] = T(value)
			}
		}
		written += block
		v.timeline.frame += int64(block)
	}
	return frames, nil
}
