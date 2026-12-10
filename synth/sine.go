package synth

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

// Sine is a reusable sine instrument. Its zero value is ready to use.
type Sine[T audio.Sample] struct{}

// NewVoice creates an idle voice with mono or front-left/front-right output.
// The voice accepts representable Hertz pitches below Nyquist, linear gain
// in [0, 1], and zero source offsets. Panning attenuates the opposite stereo
// channel linearly and has no effect in mono. Release is immediate because
// the sine voice has no envelope. Retrigger resets phase and preserves any
// fade in progress.
func (Sine[T]) NewVoice(format audio.Format) (Voice[T], error) {
	voice, err := newSineVoice[T](format)
	if err != nil {
		return nil, err
	}
	return voice, nil
}

func newSineVoice[T audio.Sample](format audio.Format) (*sineVoice[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	left, err := frontLeftChannel(format.Layout)
	if err != nil {
		return nil, err
	}
	half, offset := pcmLevels(format.Encoding)
	return &sineVoice[T]{
		format:  format.Clone(),
		left:    left,
		balance: [2]float64{1, 1},
		half:    half,
		offset:  offset,
	}, nil
}

type sineVoice[T audio.Sample] struct {
	format  audio.Format
	left    int
	balance [2]float64
	half    float64
	offset  float64

	timeline voiceTimeline
	fm       *fmState

	active bool
	phase  uint64
	step   uint64
	gain   float64
	fade   voiceFade
}

type voiceFade struct {
	gain   float64
	total  int64
	remain int64
}

func (f voiceFade) multiplier() float64 {
	if f.remain == 0 {
		return 1
	}
	return f.gain * (float64(f.remain) / float64(f.total))
}

func (v *sineVoice[T]) PCMFormat() audio.Format { return v.format.Clone() }

func (v *sineVoice[T]) Active() bool { return v.active }

func (v *sineVoice[T]) Schedule(event VoiceEvent) error {
	if err := v.timeline.validateFrame(event.Frame); err != nil {
		return err
	}
	if err := v.validateControl(event.Control); err != nil {
		return err
	}
	v.timeline.enqueue(event)
	return nil
}

func (v *sineVoice[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(v.format.Layout) {
		return 0, fmt.Errorf("synth: %w: %s buffer has wrong channel count", audio.ErrFormat, v.kind())
	}
	frames := dst.Frames()
	if err := v.timeline.validateRead(frames); err != nil {
		return 0, err
	}
	for written := 0; written < frames; {
		v.timeline.applyControls(v.apply)
		if fm := v.fm; fm != nil && fm.tickEnd != 0 {
			if v.active {
				fm.tick.AdvanceTick(v.timeline.frame, fm.tickEnd)
			}
			fm.tickEnd = 0
		}
		block := v.timeline.blockSize(frames - written)
		v.render(dst, written, written+block)
		written += block
		v.timeline.frame += int64(block)
	}
	return frames, nil
}

func (v *sineVoice[T]) validateControl(control Control) error {
	switch c := control.(type) {
	case Trigger:
		if c.OffsetSourceFrame != 0 {
			return invalidf("%s trigger requires a zero source offset", v.kind())
		}
		if err := v.validateGain(c.Gain); err != nil {
			return err
		}
		return v.validatePitch(c.Pitch)
	case Retrigger:
		if c.OffsetSourceFrame != 0 {
			return invalidf("%s retrigger requires a zero source offset", v.kind())
		}
	case SetPitch:
		return v.validatePitch(c.Pitch)
	case SetGain:
		return v.validateGain(c.Gain)
	case SetPan:
		if !(c.Pan >= -1 && c.Pan <= 1) {
			return invalidf("%s voice pan must be in [-1, 1]", v.kind())
		}
	case Fade:
		if c.Frames <= 0 {
			return invalidf("%s fade requires a positive frame count", v.kind())
		}
	case Release, Cut:
	default:
		return unsupportedf("unsupported %s voice control %T", v.kind(), control)
	}
	return nil
}

func (v *sineVoice[T]) validateGain(gain float64) error {
	if !(gain >= 0 && gain <= 1) {
		return invalidf("%s voice gain must be in [0, 1]", v.kind())
	}
	return nil
}

func (v *sineVoice[T]) validatePitch(pitch Pitch) error {
	if pitch.Kind != PitchHz {
		return invalidf("%s voice requires a Hertz pitch", v.kind())
	}
	hz, rate := pitch.Value, v.format.RateHz
	if fm := v.fm; fm != nil {
		hz *= fm.carrierRatio
		if !canOscillate(pitch.Value*fm.modulatorRatio, rate) {
			return invalidf("FM modulator pitch must be representable and below Nyquist")
		}
	}
	if !canOscillate(hz, rate) {
		return invalidf("%s pitch must be representable and below Nyquist", v.kind())
	}
	return nil
}

func canOscillate(hz float64, rate int) bool {
	return hz > 0 && hz < float64(rate)/2 && sineStep(hz, rate) != 0
}

func (v *sineVoice[T]) kind() string {
	if v.fm != nil {
		return "FM"
	}
	return "sine"
}

func (v *sineVoice[T]) setPitch(pitch Pitch) {
	hz, rate := pitch.Value, v.format.RateHz
	if fm := v.fm; fm != nil {
		fm.step = sineStep(hz*fm.modulatorRatio, rate)
		hz *= fm.carrierRatio
	}
	v.step = sineStep(hz, rate)
}

func (v *sineVoice[T]) apply(control Control) {
	switch c := control.(type) {
	case Trigger:
		v.phase = 0
		v.setPitch(c.Pitch)
		if fm := v.fm; fm != nil {
			fm.phase = 0
			fm.noteOn(v.timeline.frame)
		}
		v.gain = c.Gain
		v.fade = voiceFade{}
		v.active = true
	case Retrigger:
		v.phase = 0
		if fm := v.fm; fm != nil {
			fm.phase = 0
			if v.active && c.ResetEnvelope {
				fm.noteOn(v.timeline.frame)
			}
		}
	case SetPitch:
		v.setPitch(c.Pitch)
	case SetGain:
		v.gain = c.Gain
	case SetPan:
		if len(v.format.Layout) == 2 {
			v.balance[v.left] = 1 - max(0, c.Pan)
			v.balance[1-v.left] = 1 + min(0, c.Pan)
		}
	case Release:
		fm := v.fm
		if fm == nil || fm.envelope == nil {
			v.active = false
		} else if v.active && fm.held {
			fm.envelope.NoteOff(v.timeline.frame)
			fm.held = false
		}
	case Cut:
		v.active = false
	case Fade:
		v.fade = voiceFade{
			gain:   v.fade.multiplier(),
			total:  c.Frames,
			remain: c.Frames,
		}
	case scheduledTick:
		v.fm.tickEnd = c.end
	}
}

func (v *sineVoice[T]) render(dst audio.Buffer[T], start, end int) {
	i := start
	for ; i < end && v.active; i++ {
		frame := v.timeline.frame + int64(i-start)
		var sample float64
		if fm := v.fm; fm != nil {
			if fm.finished(frame) {
				v.active = false
				break
			}
			sample = fm.sample(v.phase, frame)
		} else {
			sample = math.Sin(float64(v.phase) * phaseToRadians)
		}
		value := v.gain * v.fade.multiplier() * sample
		for channel, plane := range dst {
			sample := value * v.balance[channel]
			if v.half != 0 {
				sample = roundIntegerPCM(v.half*sample, v.half, v.offset)
			}
			plane[i] = T(sample)
		}
		v.phase += v.step
		if v.fade.remain > 0 {
			v.fade.remain--
			v.active = v.fade.remain > 0
		}
		if v.fm != nil && v.fm.finished(frame+1) {
			v.active = false
		}
	}
	for _, plane := range dst {
		for j := i; j < end; j++ {
			plane[j] = T(v.offset)
		}
	}
}

func frontLeftChannel(layout audio.Layout) (int, error) {
	switch {
	case len(layout) == 1:
		return 0, nil
	case len(layout) == 2 && layout[0] == audio.FrontLeft && layout[1] == audio.FrontRight:
		return 0, nil
	case len(layout) == 2 && layout[0] == audio.FrontRight && layout[1] == audio.FrontLeft:
		return 1, nil
	default:
		return 0, fmt.Errorf("synth: %w: voice requires mono or front stereo", audio.ErrFormat)
	}
}
