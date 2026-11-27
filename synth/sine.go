package synth

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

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
func (Sine[T]) NewVoice(format audio.PCMFormat) (Voice[T], error) {
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	left, err := sineLeftChannel(format.Layout)
	if err != nil {
		return nil, err
	}
	half, offset := sinePCMLevels(format.Encoding)
	return &sineVoice[T]{
		format: format.Clone(), left: left, balance: [2]float64{1, 1},
		half: half, offset: offset,
	}, nil
}

type sineVoice[T audio.Sample] struct {
	format  audio.PCMFormat
	left    int
	balance [2]float64
	half    float64
	offset  float64

	frame     int64
	events    []VoiceEvent
	nextEvent int

	active bool
	phase  uint64
	step   uint64
	gain   float64
	fade   sineFade
}

type sineFade struct {
	gain   float64
	total  int64
	remain int64
}

func (f sineFade) multiplier() float64 {
	if f.remain == 0 {
		return 1
	}
	return f.gain * (float64(f.remain) / float64(f.total))
}

func (v *sineVoice[T]) PCMFormat() audio.PCMFormat { return v.format.Clone() }

func (v *sineVoice[T]) Active() bool { return v.active }

func (v *sineVoice[T]) Schedule(event VoiceEvent) error {
	if event.Frame < v.frame || event.Frame == math.MaxInt64 {
		return fmt.Errorf("sine control frame %d is outside the remaining timeline", event.Frame)
	}
	if err := v.validateControl(event.Control); err != nil {
		return err
	}
	if v.nextEvent > 0 && len(v.events) == cap(v.events) {
		remaining := copy(v.events, v.events[v.nextEvent:])
		clear(v.events[remaining:])
		v.events = v.events[:remaining]
		v.nextEvent = 0
	}
	i := v.nextEvent + sort.Search(len(v.events)-v.nextEvent, func(i int) bool {
		return v.events[v.nextEvent+i].Frame > event.Frame
	})
	v.events = slices.Insert(v.events, i, event)
	return nil
}

func (v *sineVoice[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(v.format.Layout) {
		return 0, fmt.Errorf("%w: sine buffer has wrong channel count", audio.ErrPCMFormat)
	}
	frames := dst.Samples()
	if int64(frames) > math.MaxInt64-v.frame {
		return 0, errors.New("sine voice frame position overflow")
	}

	for written := 0; written < frames; {
		for v.nextEvent < len(v.events) && v.events[v.nextEvent].Frame == v.frame {
			v.apply(v.events[v.nextEvent].Control)
			v.events[v.nextEvent] = VoiceEvent{}
			v.nextEvent++
		}
		block := frames - written
		if v.nextEvent < len(v.events) {
			block = int(min(int64(block), v.events[v.nextEvent].Frame-v.frame))
		}
		v.render(dst, written, written+block)
		written += block
		v.frame += int64(block)
	}
	if v.nextEvent == len(v.events) {
		v.events = v.events[:0]
		v.nextEvent = 0
	}
	return frames, nil
}

func (v *sineVoice[T]) validateControl(control Control) error {
	switch c := control.(type) {
	case Trigger:
		if c.OffsetSourceFrame != 0 {
			return errors.New("sine trigger requires a zero source offset")
		}
		if !(c.Gain >= 0 && c.Gain <= 1) {
			return errors.New("sine voice gain must be in [0, 1]")
		}
		return v.validatePitch(c.Pitch)
	case Retrigger:
		if c.OffsetSourceFrame != 0 {
			return errors.New("sine retrigger requires a zero source offset")
		}
	case SetPitch:
		return v.validatePitch(c.Pitch)
	case SetGain:
		if !(c.Gain >= 0 && c.Gain <= 1) {
			return errors.New("sine voice gain must be in [0, 1]")
		}
	case SetPan:
		if !(c.Pan >= -1 && c.Pan <= 1) {
			return errors.New("sine voice pan must be in [-1, 1]")
		}
	case Fade:
		if c.Frames <= 0 {
			return errors.New("sine fade requires a positive frame count")
		}
	case Release, Cut:
	default:
		return fmt.Errorf("unsupported sine voice control %T", control)
	}
	return nil
}

func (v *sineVoice[T]) validatePitch(pitch Pitch) error {
	if pitch.Kind != PitchHz {
		return errors.New("sine voice requires a Hertz pitch")
	}
	hz, rate := pitch.Value, v.format.RateHz
	if !(hz > 0 && hz < float64(rate)/2) || sineStep(hz, rate) == 0 {
		return errors.New("sine pitch must be representable and below Nyquist")
	}
	return nil
}

func (v *sineVoice[T]) apply(control Control) {
	switch c := control.(type) {
	case Trigger:
		v.phase = 0
		v.step = sineStep(c.Pitch.Value, v.format.RateHz)
		v.gain = c.Gain
		v.fade = sineFade{}
		v.active = true
	case Retrigger:
		v.phase = 0
	case SetPitch:
		v.step = sineStep(c.Pitch.Value, v.format.RateHz)
	case SetGain:
		v.gain = c.Gain
	case SetPan:
		if len(v.format.Layout) == 2 {
			v.balance[v.left] = 1 - max(0, c.Pan)
			v.balance[1-v.left] = 1 + min(0, c.Pan)
		}
	case Release, Cut:
		v.active = false
	case Fade:
		v.fade = sineFade{gain: v.fade.multiplier(), total: c.Frames, remain: c.Frames}
	}
}

func (v *sineVoice[T]) render(dst audio.Buffer[T], start, end int) {
	i := start
	for ; i < end && v.active; i++ {
		value := v.gain * v.fade.multiplier() * math.Sin(float64(v.phase)*phaseToRadians)
		for channel, plane := range dst {
			sample := value * v.balance[channel]
			if v.half != 0 {
				sample = roundSinePCM(v.half*sample, v.half, v.offset)
			}
			plane[i] = T(sample)
		}
		v.phase += v.step
		if v.fade.remain > 0 {
			v.fade.remain--
			v.active = v.fade.remain > 0
		}
	}
	for _, plane := range dst {
		for j := i; j < end; j++ {
			plane[j] = T(v.offset)
		}
	}
}

func sineLeftChannel(layout audio.ChannelLayout) (int, error) {
	switch {
	case len(layout) == 1:
		return 0, nil
	case len(layout) == 2 && layout[0] == audio.FrontLeft && layout[1] == audio.FrontRight:
		return 0, nil
	case len(layout) == 2 && layout[0] == audio.FrontRight && layout[1] == audio.FrontLeft:
		return 1, nil
	default:
		return 0, fmt.Errorf("%w: sine voice requires mono or front stereo", audio.ErrPCMFormat)
	}
}
