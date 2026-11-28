package synth

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

type pcmVoice[T audio.Sample] struct {
	format           audio.PCMFormat
	left, sourceLeft int
	samples          audio.Buffer[float64]
	sourceRate       int
	rootHz           float64
	loop, sustain    *SampleLoop
	half, offset     float64
	mixer            PCMMixer

	timeline             voiceTimeline
	envelopes            [envelopeCount]EnvelopeState
	lastTickEnd, tickEnd int64
	modValues            [envelopeCount]float64

	active, held, reverse bool
	cursor, step          float64
	firstEnd              int64
	gain, pan             float64
	fade                  voiceFade
	filter                pcmFilterState
	surround              bool
}

type scheduledTick struct{ end int64 }

func (scheduledTick) voiceControl() {}

func (v *pcmVoice[T]) PCMFormat() audio.PCMFormat { return v.format.Clone() }

func (v *pcmVoice[T]) Active() bool { return v.active }

// ScheduleTick queues intervals in chronological order. All ordinary
// controls at the first frame run before the tick envelopes advance.
func (v *pcmVoice[T]) ScheduleTick(firstFrame, endFrame int64) error {
	if err := v.timeline.validateFrame(firstFrame); err != nil {
		return err
	}
	if endFrame <= firstFrame || firstFrame < v.lastTickEnd {
		return errors.New("PCM voice ticks must be positive and nonoverlapping")
	}
	v.lastTickEnd = endFrame
	v.timeline.enqueue(VoiceEvent{Frame: firstFrame, Control: scheduledTick{end: endFrame}})
	return nil
}

func (v *pcmVoice[T]) Schedule(event VoiceEvent) error {
	if err := v.timeline.validateFrame(event.Frame); err != nil {
		return err
	}
	switch c := event.Control.(type) {
	case Trigger:
		if !v.validOffset(c.OffsetSourceFrame) || !inRange(c.Gain, 0, 1) || !positiveFinite(v.pitchStep(c.Pitch)) {
			return errors.New("invalid PCM trigger offset, gain, or pitch")
		}
	case PCMFirstPass:
		if c.EndSourceFrame <= 0 || c.EndSourceFrame > int64(len(v.samples[0])) {
			return errors.New("PCM first pass end is outside the clip")
		}
	case Retrigger:
		if !v.validOffset(c.OffsetSourceFrame) {
			return errors.New("PCM retrigger offset is outside the clip")
		}
	case SetPitch:
		if !positiveFinite(v.pitchStep(c.Pitch)) {
			return errors.New("invalid PCM pitch")
		}
	case SetGain:
		if !inRange(c.Gain, 0, 1) {
			return errors.New("PCM voice gain must be in [0, 1]")
		}
	case SetPan:
		if !inRange(c.Pan, -1, 1) {
			return errors.New("PCM voice pan must be in [-1, 1]")
		}
	case Fade:
		if c.Frames <= 0 {
			return errors.New("PCM voice fade requires a positive frame count")
		}
	case PCMFilter:
		if c.Cutoff > 127 || c.Resonance > 127 {
			return errors.New("PCM filter cutoff and resonance must be in [0, 127]")
		}
	case Release, Cut, PCMSurround:
	default:
		return fmt.Errorf("unsupported PCM voice control %T", event.Control)
	}
	v.timeline.enqueue(event)
	return nil
}

func positiveFinite(value float64) bool { return value > 0 && !math.IsInf(value, 0) }

func inRange(value, low, high float64) bool { return value >= low && value <= high }

func (v *pcmVoice[T]) validOffset(offset int64) bool {
	return offset >= 0 && offset < int64(len(v.samples[0]))
}

func (v *pcmVoice[T]) pitchStep(pitch Pitch) float64 {
	switch pitch.Kind {
	case PitchHz:
		return (float64(v.sourceRate) / float64(v.format.RateHz)) * (pitch.Value / v.rootHz)
	case PitchSampleStep:
		return pitch.Value
	default:
		return 0
	}
}

func (v *pcmVoice[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if len(dst) != len(v.format.Layout) {
		return 0, fmt.Errorf("%w: PCM voice buffer has wrong channel count", audio.ErrPCMFormat)
	}
	frames := dst.Samples()
	if err := v.timeline.validateRead(frames); err != nil {
		return 0, err
	}
	for written := 0; written < frames; {
		v.timeline.applyControls(v.apply)
		if v.tickEnd != 0 {
			if v.active {
				for _, state := range v.envelopes {
					if tick, ok := state.(TickEnvelopeState); ok {
						tick.AdvanceTick(v.timeline.frame, v.tickEnd)
					}
				}
			}
			v.tickEnd = 0
		}
		block := v.timeline.blockSize(frames - written)
		v.render(dst, written, written+block)
		written += block
		v.timeline.frame += int64(block)
	}
	return frames, nil
}

func (v *pcmVoice[T]) apply(control Control) {
	switch c := control.(type) {
	case Trigger:
		v.cursor, v.step, v.gain = float64(c.OffsetSourceFrame), v.pitchStep(c.Pitch), c.Gain
		v.fade = voiceFade{}
		v.firstEnd = 0
		v.noteOn()
	case PCMFirstPass:
		if float64(c.EndSourceFrame) > v.cursor {
			v.firstEnd = c.EndSourceFrame
		}
	case Retrigger:
		if v.active {
			v.cursor, v.reverse, v.active = float64(c.OffsetSourceFrame), false, true
			v.firstEnd = 0
			if c.ResetEnvelope {
				v.noteOn()
			}
		}
	case SetPitch:
		v.step = v.pitchStep(c.Pitch)
	case SetGain:
		v.gain = c.Gain
	case SetPan:
		v.pan = c.Pan
	case PCMFilter:
		v.filter.configure(c, v.format.RateHz)
	case PCMSurround:
		v.surround = c.Enabled
	case Release:
		if v.active && v.held {
			v.held = false
			if v.sustain != nil {
				v.reverse = false
			}
			v.active = v.envelopes[volumeEnvelope] != nil
			for _, state := range v.envelopes {
				if state != nil {
					state.NoteOff(v.timeline.frame)
				}
			}
		}
	case Cut:
		v.active = false
	case Fade:
		v.fade = voiceFade{gain: v.fade.multiplier(), total: c.Frames, remain: c.Frames}
	case scheduledTick:
		v.tickEnd = c.end
	}
}

func (v *pcmVoice[T]) noteOn() {
	v.active, v.held, v.reverse = true, true, false
	for _, state := range v.envelopes {
		if state != nil {
			state.NoteOn(v.timeline.frame)
		}
	}
}

func (v *pcmVoice[T]) render(dst audio.Buffer[T], start, end int) {
	finite, _ := v.envelopes[volumeEnvelope].(FiniteEnvelopeState)
	i := start
	for ; i < end && v.active; i++ {
		frame := v.timeline.frame + int64(i-start)
		if finite != nil && !v.held && finite.Finished(frame) {
			v.active = false
			break
		}
		level, pan, step := v.modulation(frame)
		loop := v.currentLoop()
		left, right := v.interpolate(loop)
		if v.filter.enabled {
			left, right = v.filter.process(0, left), v.filter.process(1, right)
		}
		gain := v.gain * level * v.fade.multiplier()
		if v.mixer == PCMImpulseTracker {
			gain = -gain
		}
		if len(dst) == 1 {
			dst[0][i] = v.encode(gain * (0.5*left + 0.5*right))
		} else {
			if v.surround {
				right = -right
			}
			leftGain, rightGain := 1-max(0, pan), 1+min(0, pan)
			if v.mixer == PCMImpulseTracker {
				leftGain, rightGain = .5*(1-pan), .5*(1+pan)
			}
			dst[v.left][i] = v.encode(gain * left * leftGain)
			dst[1-v.left][i] = v.encode(gain * right * rightGain)
		}
		v.advance(step, loop)
		if v.fade.remain > 0 {
			v.fade.remain--
			v.active = v.active && v.fade.remain > 0
		}
		if finite != nil && !v.held && finite.Finished(frame+1) {
			v.active = false
		}
	}
	for _, plane := range dst {
		for j := i; j < end; j++ {
			plane[j] = T(v.offset)
		}
	}
}

func (v *pcmVoice[T]) modulation(frame int64) (level, pan, step float64) {
	v.modValues = [envelopeCount]float64{1, 0, 0}
	values := &v.modValues
	for target, state := range v.envelopes {
		if state != nil {
			state.FillValues(frame, values[target:target+1])
			if math.IsNaN(values[target]) || math.IsInf(values[target], 0) {
				values[target] = 0
			}
		}
	}
	step = v.step
	if pitch := values[pitchEnvelope]; pitch != 0 {
		if modulated := step * math.Exp2(pitch/12); positiveFinite(modulated) {
			step = modulated
		}
	}
	return max(0, min(1, values[volumeEnvelope])),
		max(-1, min(1, v.pan+values[panEnvelope])), step
}

func (v *pcmVoice[T]) encode(value float64) T {
	if v.half != 0 {
		return T(roundIntegerPCM(v.half*value, v.half, v.offset))
	}
	return T(value)
}

func (v *pcmVoice[T]) configuredLoop() *SampleLoop {
	if v.held && v.sustain != nil {
		return v.sustain
	}
	return v.loop
}

func (v *pcmVoice[T]) currentLoop() *SampleLoop {
	loop := v.configuredLoop()
	if v.firstEnd != 0 || loop == nil || v.cursor >= float64(loop.EndFrame) {
		return nil
	}
	return loop
}

func (v *pcmVoice[T]) interpolate(loop *SampleLoop) (left, right float64) {
	i := int(v.cursor)
	if v.mixer == PCMImpulseTracker {
		return v.interpolateTracker(i, loop)
	}
	next := min(i+1, len(v.samples[0])-1)
	if v.firstEnd != 0 && int64(i+1) == v.firstEnd {
		next = i
		if loop := v.configuredLoop(); loop != nil {
			next = int(loop.StartFrame)
		}
	} else if loop != nil && loop.Mode == LoopForward && int64(i+1) == loop.EndFrame {
		next = int(loop.StartFrame)
	}
	fraction := v.cursor - float64(i)
	plane := v.samples[v.sourceLeft]
	left = (1-fraction)*plane[i] + fraction*plane[next]
	if len(v.samples) == 1 {
		return left, left
	}
	plane = v.samples[1-v.sourceLeft]
	return left, (1-fraction)*plane[i] + fraction*plane[next]
}

func (v *pcmVoice[T]) interpolateTracker(index int, loop *SampleLoop) (left, right float64) {
	end := len(v.samples[0])
	taps := [4]int{max(0, index-1), index, min(end-1, index+1), min(end-1, index+2)}
	if loop != nil {
		start, end := int(loop.StartFrame), int(loop.EndFrame)
		for i := 2; i < len(taps); i++ {
			source := index + i - 1
			if source >= end {
				if loop.Mode == LoopPingPong {
					taps[i] = max(start, 2*end-source-1)
				} else {
					taps[i] = start + (source-end)%(end-start)
				}
			}
		}
	}
	fraction := v.cursor - float64(index)
	left = cubicTracker(v.samples[v.sourceLeft], taps, fraction)
	if len(v.samples) == 1 {
		return left, left
	}
	return left, cubicTracker(v.samples[1-v.sourceLeft], taps, fraction)
}

func cubicTracker(plane []float64, taps [4]int, fraction float64) float64 {
	first, current, next, last := plane[taps[0]], plane[taps[1]], plane[taps[2]], plane[taps[3]]
	a := last + 3*current - 3*next - first
	b := 3*first - 6*current + 3*next
	c := 6*next - 2*first - last - 3*current
	return (((a*fraction+b)*fraction+c)*fraction)/6 + current
}

func (v *pcmVoice[T]) advance(step float64, loop *SampleLoop) {
	next := v.cursor + step
	if v.firstEnd != 0 {
		if next < float64(v.firstEnd) {
			v.cursor = next
			return
		}
		step = next - float64(v.firstEnd)
		v.firstEnd = 0
		loop = v.configuredLoop()
		if loop == nil {
			v.active = false
			return
		}
		v.cursor = float64(loop.StartFrame)
		next = v.cursor + step
	}
	if loop == nil || next < float64(loop.StartFrame) {
		v.cursor = next
		v.active = next < float64(len(v.samples[0]))
		return
	}
	start, end := float64(loop.StartFrame), float64(loop.EndFrame)
	if loop.Mode == LoopForward {
		if next >= end {
			next = start + math.Mod(next-start, end-start)
		}
		v.cursor = next
		return
	}

	span := end - start - 1
	if span == 0 {
		v.cursor = start
		return
	}
	period := 2 * span
	position := v.cursor - start
	if v.reverse {
		position = period - position
	}
	position = math.Mod(position+step, period)
	v.reverse = position >= span
	if v.reverse {
		position = period - position
	}
	v.cursor = start + position
}
