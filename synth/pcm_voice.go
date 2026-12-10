package synth

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

// TrackerClickDecay approximates the tracker WAV driver's integer
// click-removal decay.
const TrackerClickDecay float64 = 4095.0 / 4096

type pcmVoice[T audio.Sample] struct {
	pcmClip
	format         audio.Format
	left           int
	round          audio.PCMRounder
	mixer          PCMMixer
	trackerMono    bool
	trackerGain    [2]int32
	trackerTail    [2]float64
	trackerTickEnd int64
	trackerTailEnd int64
	trackerCut     bool
	trackerCutEnd  int64
	trackerWrap    bool
	trackerWrapEnd int64
	declickEnd     bool
	endTail        [2]float64

	timeline             voiceTimeline
	envelopes            [envelopeCount]EnvelopeState
	lastTickEnd, tickEnd int64
	modValues            [envelopeCount]float64

	active, held, reverse bool
	cursor, step          float64
	reflectPhase          float64
	reflectLoop           *SampleLoop
	firstEnd              int64
	gain, pan             float64
	fade                  voiceFade
	filter                pcmFilterState
	surround              bool
}

type scheduledTick struct{ end int64 }

func (scheduledTick) voiceControl() {}

type trackerClipSwap struct {
	clip  pcmClip
	mixer PCMMixer
	held  bool
}

func (trackerClipSwap) voiceControl() {}

func (v *pcmVoice[T]) PCMFormat() audio.Format { return v.format.Clone() }

func (v *pcmVoice[T]) Active() bool {
	return v.active || v.trackerTailEnd > v.timeline.frame || v.endTail != [2]float64{}
}

func (v *pcmVoice[T]) RunningBackward() bool { return v.reverse }

// ScheduleTick queues intervals in chronological order. All ordinary
// controls at the first frame run before the tick envelopes advance.
func (v *pcmVoice[T]) ScheduleTick(firstFrame, endFrame int64) error {
	if err := v.timeline.validateFrame(firstFrame); err != nil {
		return err
	}
	if endFrame <= firstFrame || firstFrame < v.lastTickEnd {
		return invalidf("PCM voice ticks must be positive and nonoverlapping")
	}
	v.lastTickEnd = endFrame
	v.timeline.enqueue(VoiceEvent{
		Frame:   firstFrame,
		Control: scheduledTick{end: endFrame},
	})
	return nil
}

func (v *pcmVoice[T]) Schedule(event VoiceEvent) error {
	if err := v.timeline.validateFrame(event.Frame); err != nil {
		return err
	}
	switch c := event.Control.(type) {
	case Trigger:
		if !v.validOffset(c.OffsetSourceFrame) || !inRange(c.Gain, 0, 1) || !v.validPitch(c.Pitch) {
			return invalidf("invalid PCM trigger offset, gain, or pitch")
		}
	case PCMFirstPass:
		if c.EndSourceFrame <= 0 || c.EndSourceFrame > int64(len(v.samples[0])) {
			return invalidf("PCM first pass end is outside the clip")
		}
	case Retrigger:
		if !v.validOffset(c.OffsetSourceFrame) {
			return invalidf("PCM retrigger offset is outside the clip")
		}
	case SetPitch:
		if !v.validPitch(c.Pitch) {
			return invalidf("invalid PCM pitch")
		}
	case SetGain:
		if !inRange(c.Gain, 0, 1) {
			return invalidf("PCM voice gain must be in [0, 1]")
		}
	case SetPan:
		if !inRange(c.Pan, -1, 1) {
			return invalidf("PCM voice pan must be in [-1, 1]")
		}
	case Fade:
		if c.Frames <= 0 {
			return invalidf("PCM voice fade requires a positive frame count")
		}
	case PCMFilter:
		if c.Cutoff > 127 || c.Resonance > 127 {
			return invalidf("PCM filter cutoff and resonance must be in [0, 127]")
		}
	case PCMTrackerCut, PCMTrackerResetMix:
		if v.mixer != PCMImpulseTracker {
			return unsupportedf("tracker mixer control requires the Impulse Tracker WAV mixer")
		}
	case trackerClipSwap:
		if v.mixer != PCMImpulseTracker || c.mixer != PCMImpulseTracker || c.clip.samples.Frames() == 0 {
			return invalidf("tracker clip swap requires a clip and voice with the Impulse Tracker WAV mixer")
		}
	case Release, Cut, PCMSurround:
	default:
		return unsupportedf("unsupported PCM voice control %T", event.Control)
	}
	v.timeline.enqueue(event)
	return nil
}

func (v *pcmVoice[T]) validPitch(pitch Pitch) bool {
	return (pitch.Kind == PitchSampleStep && pitch.Value == 0) || positiveFinite(v.pitchStep(pitch))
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
		return 0, fmt.Errorf("synth: %w: PCM voice buffer has wrong channel count", audio.ErrFormat)
	}
	frames := dst.Frames()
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
		if v.trackerWrap && v.trackerWrapEnd == 0 {
			v.wrapReleasedSustain()
		}
		block := v.timeline.blockSize(frames - written)
		if remaining := v.trackerWrapEnd - v.timeline.frame; remaining > 0 && remaining < int64(block) {
			block = int(remaining)
		}
		if remaining := v.trackerCutEnd - v.timeline.frame; remaining > 0 && remaining < int64(block) {
			block = int(remaining)
		}
		v.render(dst, written, written+block)
		written += block
		v.timeline.frame += int64(block)
		if v.trackerWrap && v.timeline.frame >= v.trackerWrapEnd {
			v.wrapReleasedSustain()
		}
		if v.trackerCutEnd != 0 && v.timeline.frame >= v.trackerCutEnd {
			v.active = false
		}
	}
	return frames, nil
}

func (v *pcmVoice[T]) apply(control Control) {
	switch c := control.(type) {
	case Trigger:
		v.cursor, v.step, v.gain = float64(c.OffsetSourceFrame), v.pitchStep(c.Pitch), c.Gain
		v.fade = voiceFade{}
		v.firstEnd = 0
		v.reflectLoop = nil
		v.noteOn()
	case PCMFirstPass:
		if float64(c.EndSourceFrame) > v.cursor {
			v.firstEnd = c.EndSourceFrame
		}
	case Retrigger:
		if v.active {
			v.cursor, v.reverse, v.active = float64(c.OffsetSourceFrame), false, true
			v.firstEnd = 0
			v.reflectLoop = nil
			v.trackerWrap, v.trackerWrapEnd = false, 0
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
		if v.mixer != PCMImpulseTracker || int(c.Cutoff)*int(c.Envelope) != 127*255 || c.Resonance != 0 {
			v.filter.configure(c, v.format.RateHz)
		}
	case PCMSurround:
		v.surround = c.Enabled
	case Release:
		if v.active && v.held {
			v.held = false
			if v.sustain != nil {
				v.reflectLoop = nil
				if v.mixer == PCMImpulseTracker && v.loop != nil {
					start, end := float64(v.loop.StartFrame), float64(v.loop.EndFrame)
					if v.cursor >= end {
						if v.loop.Mode == LoopForward {
							// The WAV driver finishes this mix tick before
							// folding a cursor past the new loop end.
							v.trackerWrap = true
							if v.trackerTickEnd > v.timeline.frame {
								v.trackerWrapEnd = v.trackerTickEnd
							}
						} else {
							v.cursor = start + math.Mod(v.cursor-start, end-start)
						}
					}
					if v.loop.Mode != LoopPingPong {
						v.reverse = false
					}
				} else {
					v.reverse = false
				}
			}
			v.active = v.envelopes[volumeEnvelope] != nil
			for _, state := range v.envelopes {
				if state != nil {
					state.NoteOff(v.timeline.frame)
				}
			}
		}
	case Cut:
		v.active, v.trackerTailEnd = false, 0
		v.endTail = [2]float64{}
	case PCMTrackerResetMix:
		v.trackerGain = [2]int32{}
		v.filter = pcmFilterState{}
	case PCMTrackerCut:
		v.trackerCut = true
		if v.trackerCutEnd == 0 && v.trackerTickEnd > v.timeline.frame {
			v.trackerCutEnd = v.trackerTickEnd
		}
	case trackerClipSwap:
		if v.active {
			v.pcmClip = c.clip
			v.cursor, v.firstEnd, v.reverse, v.held = 0, 0, false, c.held
			v.trackerWrap, v.trackerWrapEnd = false, 0
		}
	case Fade:
		v.fade = voiceFade{
			gain:   v.fade.multiplier(),
			total:  c.Frames,
			remain: c.Frames,
		}
	case scheduledTick:
		v.tickEnd = c.end
		if v.mixer == PCMImpulseTracker {
			v.trackerTickEnd = c.end
			if v.trackerWrap && v.trackerWrapEnd == 0 {
				v.trackerWrapEnd = c.end
			}
			if v.trackerCut && v.trackerCutEnd == 0 {
				v.trackerCutEnd = c.end
			}
		}
	}
}

func (v *pcmVoice[T]) noteOn() {
	v.active, v.held, v.reverse = true, true, false
	v.endTail = [2]float64{}
	v.trackerCut, v.trackerCutEnd, v.trackerTailEnd = false, 0, 0
	v.trackerWrap, v.trackerWrapEnd = false, 0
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
		} else if v.mixer == PCMImpulseTracker {
			// The WAV mixer keeps the two previous outputs even before
			// the first filter coefficient update.
			v.filter.older, v.filter.recent = v.filter.recent, [2]float64{left, right}
		}
		gain := v.gain * level * v.fade.multiplier()
		if v.trackerCut {
			gain = 0
		}
		if v.mixer == PCMImpulseTracker {
			leftGain, rightGain := gain, gain
			if !v.trackerMono {
				leftGain, rightGain = gain*.5*(1-pan), gain*.5*(1+pan)
			}
			left = compressTrackerSample(left) * v.trackerRamp(0, leftGain)
			right = compressTrackerSample(right) * v.trackerRamp(1, rightGain)
			if v.surround {
				right = -right
			}
			v.trackerTail = [2]float64{left, right}
			v.writeMix(dst, i, left, right)
		} else if len(dst) == 1 {
			left = gain * (0.5*left + 0.5*right)
			right = left
			dst[0][i] = v.encode(left)
		} else {
			if v.surround {
				right = -right
			}
			leftPan, rightPan := v.panLaw.gains(pan)
			left, right = gain*left*leftPan, gain*right*rightPan
			v.writeMix(dst, i, left, right)
		}
		v.advance(step, loop)
		if !v.active {
			if v.mixer == PCMImpulseTracker {
				v.trackerTailEnd = v.trackerTickEnd
			} else if v.declickEnd {
				v.endTail = [2]float64{decayPCMEndTail(left), decayPCMEndTail(right)}
			}
		}
		if v.fade.remain > 0 {
			v.fade.remain--
			v.active = v.active && v.fade.remain > 0
		}
		if finite != nil && !v.held && finite.Finished(frame+1) {
			v.active = false
		}
	}
	for i < end && v.timeline.frame+int64(i-start) < v.trackerTailEnd {
		v.writeMix(dst, i, v.trackerTail[0], v.trackerTail[1])
		v.trackerTail[0] *= TrackerClickDecay
		v.trackerTail[1] *= TrackerClickDecay
		i++
	}
	for i < end && v.endTail != [2]float64{} {
		v.writeMix(dst, i, v.endTail[0], v.endTail[1])
		v.endTail[0] = decayPCMEndTail(v.endTail[0])
		v.endTail[1] = decayPCMEndTail(v.endTail[1])
		i++
	}
	silence := T(v.round.Round(0))
	for _, plane := range dst {
		for j := i; j < end; j++ {
			plane[j] = silence
		}
	}
}

func decayPCMEndTail(level float64) float64 {
	if math.Abs(level) < 1.0/(1<<24) {
		return 0
	}
	return level * (255.0 / 256)
}

func (law PCMPanLaw) gains(pan float64) (left, right float64) {
	if law == PCMSquareRootPan {
		return math.Sqrt((1 - pan) / 2), math.Sqrt((1 + pan) / 2)
	}
	return 1 - max(0, pan), 1 + min(0, pan)
}

func (v *pcmVoice[T]) writeMix(dst audio.Buffer[T], frame int, left, right float64) {
	if len(dst) == 1 {
		dst[0][frame] = v.encode(.5*left + .5*right)
	} else {
		dst[v.left][frame], dst[1-v.left][frame] = v.encode(left), v.encode(right)
	}
}

func compressTrackerSample(sample float64) float64 {
	if magnitude := math.Abs(sample); magnitude > 1 {
		return math.Copysign(1+math.Log2(magnitude)*(22713.0/32768), sample)
	}
	return sample
}

func (v *pcmVoice[T]) trackerRamp(channel int, gain float64) float64 {
	const scale = 1 << 14
	current := v.trackerGain[channel]
	target := int32(gain * scale)
	if target >= current {
		target += 255
	}
	v.trackerGain[channel] += (target - current) >> 8
	return -float64(current) / scale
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
	if v.format.Encoding.Kind != audio.FloatPCM {
		return T(v.round.Round(value))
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
		return v.interpolateTracker(i)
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

func (v *pcmVoice[T]) interpolateTracker(index int) (left, right float64) {
	last := len(v.samples[0]) - 1
	taps := [4]int{max(0, index-1), index, index + 1, index + 2}
	// The original WAV driver pads the normal loop, including while a
	// different sustain loop is active.
	for i, tap := range taps {
		if loop := v.loop; loop != nil && tap >= int(loop.EndFrame) && tap < int(loop.EndFrame)+2 {
			offset := tap - int(loop.EndFrame)
			if loop.Mode == LoopPingPong {
				tap = max(0, int(loop.EndFrame)-1-offset)
			} else {
				tap = int(loop.StartFrame) + offset%int(loop.EndFrame-loop.StartFrame)
			}
		}
		taps[i] = min(tap, last)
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

func (v *pcmVoice[T]) wrapReleasedSustain() {
	start, end := float64(v.loop.StartFrame), float64(v.loop.EndFrame)
	v.cursor = start + math.Mod(v.cursor-start, end-start)
	v.trackerWrap, v.trackerWrapEnd = false, 0
}

func (v *pcmVoice[T]) advance(step float64, loop *SampleLoop) {
	if v.trackerWrap {
		v.cursor += step
		return
	}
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
		v.reflectLoop = nil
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

	if v.mixer == PCMImpulseTracker {
		v.advanceTrackerLoop(step, start, end)
		return
	}

	if loop.Mode == LoopPingPongExclusiveEnd {
		length := end - start
		if v.reflectLoop != loop {
			v.reflectLoop = loop
			v.reflectPhase = v.cursor - start
		}
		phase := math.Mod(v.reflectPhase+step, 2*length)
		v.reflectPhase = phase
		if phase >= length {
			phase = 2*length - phase
		}
		v.cursor = start + min(length-1, max(0, phase))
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

// The IT WAV driver reflects the whole sample index and the fractional word
// separately. The loop endpoint differs by one sample at integral phases.
func (v *pcmVoice[T]) advanceTrackerLoop(step, start, end float64) {
	span := end - start
	if span <= 1 {
		v.cursor = start
		return
	}
	if v.reverse {
		v.cursor -= step
		if v.cursor < start+1 {
			whole := math.Floor(v.cursor)
			fraction := v.cursor - whole
			offset := math.Mod(start-whole, 2*span)
			if offset >= span {
				v.cursor = end - 1 - (offset - span) + fraction
				if math.Floor(v.cursor) == start {
					v.reverse = false
					v.cursor = start + complementaryFraction(fraction)
				}
			} else {
				v.cursor = start + offset + complementaryFraction(fraction)
				v.reverse = false
			}
		}
		return
	}
	v.cursor += step
	if v.cursor >= end {
		whole := math.Floor(v.cursor)
		fraction := v.cursor - whole
		offset := math.Mod(whole-end, 2*span)
		if offset >= span {
			v.cursor = start + offset - span + fraction
		} else {
			v.cursor = end - 1 - offset
			if v.cursor != start {
				v.cursor += complementaryFraction(fraction)
				v.reverse = true
			} else {
				v.cursor += fraction
			}
		}
	}
}

func complementaryFraction(fraction float64) float64 {
	if fraction == 0 {
		return 0
	}
	return 1 - fraction
}

// TakeSampleEndTail transfers the residual at the end of the final tick to
// the player. The mixer can continue the decay after it retires this voice.
func (v *pcmVoice[T]) TakeSampleEndTail() [2]float64 {
	if v.active || v.trackerTailEnd == 0 || v.timeline.frame < v.trackerTailEnd {
		return [2]float64{}
	}
	left, right := v.trackerTail[0], v.trackerTail[1]
	v.trackerTailEnd = 0
	if len(v.format.Layout) == 1 {
		return [2]float64{(left + right) * .5}
	}
	if v.left == 1 {
		return [2]float64{right, left}
	}
	return [2]float64{left, right}
}
