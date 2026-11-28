package it

import (
	"math"

	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

const instrumentVoiceLimit = 256

const (
	noteCut = iota
	noteContinue
	noteRelease
	noteFade
)

type envelopeState struct {
	tick, point int
	held        float64
	enabled     bool
}

type voiceState struct {
	id                                     tracker.VoiceID
	channel                                int
	instrument                             *Instrument
	note, sample, action, vibratoPhase     uint8
	fade, vibratoDepth                     int
	released, fading                       bool
	envelopes                              [3]envelopeState
	gain, pan, frequency                   float64
	randomVolume                           float64
	outputGain, outputPan, outputFrequency float64
	cutoff, resonance                      uint8
	surround, outputSurround               bool
	outputFilter                           synth.PCMFilter
}

func (r *Replay[T]) trigger(
	ctx *tracker.TickContext, index int, trigger synth.Trigger,
	instrument *Instrument, sample, note uint8, pan float64, replace bool,
) error {
	state := &r.channels[index]
	old := &state.voice
	if instrument != nil && !replace {
		if err := r.checkDuplicates(ctx, index, instrument, sample, note); err != nil {
			return err
		}
	}
	prior := tracker.CutPrior
	if r.options.ImpulseTrackerWAV {
		prior = tracker.KeepPrior
	}
	if r.options.ImpulseTrackerWAV && ctx.VoicePresent(old.id) && (replace || old.action == noteCut) {
		if err := r.voiceAction(ctx, old, noteCut); err != nil {
			return err
		}
	}
	if !replace && ctx.VoicePresent(old.id) && old.action != noteCut {
		if err := r.voiceAction(ctx, old, old.action); err != nil {
			return err
		}
		r.tails = append(r.tails, *old)
		prior = tracker.KeepPrior
	}
	if instrument != nil {
		r.pruneTails(ctx)
		active := len(r.tails)
		for ch := range r.channels {
			if ch != index && ctx.VoicePresent(r.channels[ch].voice.id) {
				active++
			}
		}
		if active >= instrumentVoiceLimit && len(r.tails) != 0 {
			quietest := 0
			for i := 1; i < len(r.tails); i++ {
				if r.tails[i].outputGain < r.tails[quietest].outputGain {
					quietest = i
				}
			}
			if err := r.voiceAction(ctx, &r.tails[quietest], noteCut); err != nil {
				return err
			}
		}
	}
	ch := tracker.ChannelID(index)
	id, err := ctx.StartVoice(ch, tracker.InstrumentID(sample), trigger, prior)
	if err != nil {
		return err
	}
	voice := voiceState{
		id: id, channel: index, instrument: instrument, sample: sample, note: note, fade: 1024,
		outputGain: trigger.Gain, outputPan: pan, outputFrequency: trigger.Pitch.Value * float64(ctx.RateHz()),
		outputFilter: synth.PCMFilter{Cutoff: 127, Envelope: 255},
	}
	r.setVoiceInstrument(state, &voice, instrument, note, old)
	if instrument != nil && !state.explicitPan && r.module.Flags&1 != 0 {
		pan = state.pan * float64(r.module.Separation) / 128
	}
	voice.outputPan = pan
	state.voice = voice
	return ctx.Emit(id, synth.SetPanAt(ctx.Frame(), pan))
}

func (r *Replay[T]) setVoiceInstrument(state *channelState, voice *voiceState, instrument *Instrument, note uint8, old *voiceState) {
	voice.instrument, voice.note, voice.fade = instrument, note, 1024
	voice.fading, voice.released = false, false
	voice.envelopes = [3]envelopeState{}
	voice.envelopes[0].held, voice.randomVolume = 64, 1
	if instrument != nil {
		voice.action = min(instrument.NewNoteAction, noteFade)
		volumeRand, panRand := int(int8(r.random())), int(int8(r.random()))
		if instrument.RandomVolume != 0 {
			sampleVolume := int(r.module.Samples[voice.sample-1].GlobalVolume) * int(instrument.GlobalVolume) / 64
			if sampleVolume > 0 {
				delta := (int(instrument.RandomVolume)*volumeRand)>>6 + 1
				scaled := min(128, max(0, sampleVolume+delta*sampleVolume/199))
				voice.randomVolume = float64(scaled) / float64(sampleVolume)
			}
		}
		if !state.surround {
			pitchPan := (int(note) - int(instrument.PitchPanCenter)) * int(instrument.PitchPanSeparation) >> 3
			randomPan := int(instrument.RandomPan) * panRand >> 7
			if !state.explicitPan {
				state.pan = min(1, max(-1, state.pan+float64(pitchPan+randomPan)/32))
			}
		}
		for i, env := range []*Envelope{&instrument.VolumeEnvelope, &instrument.PanEnvelope, &instrument.PitchEnvelope} {
			if env.Flags&8 != 0 && old != nil && old.instrument == instrument && old.id != 0 {
				voice.envelopes[i] = old.envelopes[i]
			}
			voice.envelopes[i].enabled = env.Flags&1 != 0
		}
	}
}

func (r *Replay[T]) pruneTails(ctx *tracker.TickContext) {
	live := r.tails[:0]
	for _, voice := range r.tails {
		if ctx.VoicePresent(voice.id) {
			live = append(live, voice)
		}
	}
	r.tails = live
}

func (r *Replay[T]) checkDuplicates(ctx *tracker.TickContext, channel int, inst *Instrument, sample, note uint8) error {
	action := noteCut
	switch inst.DuplicateAction {
	case 1:
		action = noteRelease
	case 2:
		action = noteFade
	}
	match := func(voice *voiceState) bool {
		if voice.channel != channel || voice.instrument != inst || !ctx.VoicePresent(voice.id) {
			return false
		}
		switch inst.DuplicateCheck {
		case 1:
			return voice.note == note
		case 2:
			return voice.sample == sample
		case 3:
			return true
		default:
			return false
		}
	}
	foreground := &r.channels[channel].voice
	if match(foreground) {
		if err := r.voiceAction(ctx, foreground, uint8(action)); err != nil {
			return err
		}
	}
	for i := range r.tails {
		voice := &r.tails[i]
		if match(voice) {
			if err := r.voiceAction(ctx, voice, uint8(action)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Replay[T]) voiceAction(ctx *tracker.TickContext, voice *voiceState, action uint8) error {
	if voice.id == 0 || !ctx.VoicePresent(voice.id) {
		return nil
	}
	switch action {
	case noteCut:
		event := synth.CutAt(ctx.Frame())
		if r.options.ImpulseTrackerWAV {
			event.Control = synth.PCMTrackerCut{}
		}
		err := ctx.Emit(voice.id, event)
		voice.id = 0
		return err
	case noteRelease:
		if voice.released {
			return nil
		}
		voice.released = true
		if inst := voice.instrument; inst != nil && (!voice.envelopes[0].enabled || inst.VolumeEnvelope.Flags&2 != 0) {
			voice.fading = true
		}
		return ctx.Emit(voice.id, synth.ReleaseAt(ctx.Frame()))
	case noteFade:
		voice.fading = true
	}
	return nil
}

func (e *envelopeState) step(curve *Envelope, released bool) (float64, bool) {
	if !e.enabled || len(curve.Points) == 0 {
		return e.held, false
	}
	points := curve.Points
	node := points[e.point]
	value := float64(node.Value)
	if next := e.point + 1; next < len(points) && points[next].Tick > node.Tick {
		fraction := float64(e.tick-node.Tick) / float64(points[next].Tick-node.Tick)
		value += float64(int(points[next].Value)-int(node.Value)) * max(0, fraction)
	}
	e.held = value
	if e.point == int(curve.SustainEnd) && curve.Flags&4 != 0 && !released && e.tick >= node.Tick {
		e.point, e.tick = int(curve.SustainStart), points[curve.SustainStart].Tick
		return value, false
	}
	if e.point == int(curve.LoopEnd) && curve.Flags&2 != 0 && e.tick >= node.Tick {
		e.point, e.tick = int(curve.LoopStart), points[curve.LoopStart].Tick
		return value, false
	}
	if e.point+1 == len(points) && e.tick >= node.Tick {
		e.enabled = false
		return value, true
	}
	e.tick++
	for e.point+1 < len(points) && e.tick >= points[e.point+1].Tick {
		e.point++
	}
	return value, false
}

func (r *Replay[T]) instrumentControl(ctx *tracker.TickContext, channel int, command uint8) error {
	voice := &r.channels[channel].voice
	switch {
	case command < 3:
		for i := range r.tails {
			tail := &r.tails[i]
			if tail.channel == channel {
				action := [...]uint8{noteCut, noteRelease, noteFade}[command]
				if err := r.voiceAction(ctx, tail, action); err != nil {
					return err
				}
			}
		}
	case command < 7:
		voice.action = command - 3
	case command < 13:
		voice.envelopes[(command-7)/2].enabled = command%2 == 0
	}
	return nil
}

func (r *Replay[T]) advanceVoice(ctx *tracker.TickContext, voice *voiceState, gain, pan, frequency float64) error {
	if voice.id == 0 || !ctx.VoicePresent(voice.id) {
		return nil
	}
	filter := synth.PCMFilter{Cutoff: voice.cutoff, Resonance: voice.resonance, Envelope: 255}
	var panMotion float64
	if instrument := voice.instrument; instrument != nil {
		volume, finished := voice.envelopes[0].step(&instrument.VolumeEnvelope, voice.released)
		if finished && volume == 0 {
			return r.voiceAction(ctx, voice, noteCut)
		}
		voice.fading = voice.fading || finished
		if voice.fading {
			voice.fade = max(0, voice.fade-instrument.Fadeout)
			if voice.fade == 0 {
				return r.voiceAction(ctx, voice, noteCut)
			}
		}
		gain *= min(1, max(0, volume/64)) * float64(voice.fade) / 1024 * voice.randomVolume
		pan = min(1, max(-1, pan))
		panMotion, _ = voice.envelopes[1].step(&instrument.PanEnvelope, voice.released)
		pitch, _ := voice.envelopes[2].step(&instrument.PitchEnvelope, voice.released)
		if instrument.PitchEnvelope.Flags&128 == 0 {
			frequency = r.linearModulation(frequency, pitch*32)
		} else if len(instrument.PitchEnvelope.Points) != 0 {
			filter.Envelope = uint8(min(255, max(0, int(pitch*4+128))))
		}
	}
	sample := &r.module.Samples[voice.sample-1]
	if sample.VibratoDepth != 0 && sample.VibratoSpeed != 0 {
		voice.vibratoDepth = min(int(sample.VibratoDepth)<<8, voice.vibratoDepth+int(sample.VibratoRate))
		voice.vibratoPhase += sample.VibratoSpeed
		delta := (r.wave(sample.VibratoType&3, voice.vibratoPhase) * (voice.vibratoDepth >> 8)) >> 6
		frequency = r.linearModulation(frequency, float64(delta))
	}
	if filter != voice.outputFilter {
		voice.outputFilter = filter
		if err := ctx.Emit(voice.id, synth.VoiceEvent{Frame: ctx.Frame(), Control: filter}); err != nil {
			return err
		}
	}
	if voice.surround != voice.outputSurround {
		voice.outputSurround = voice.surround
		event := synth.VoiceEvent{Frame: ctx.Frame(), Control: synth.PCMSurround{Enabled: voice.surround}}
		if err := ctx.Emit(voice.id, event); err != nil {
			return err
		}
	}
	if voice.surround || r.module.Flags&1 == 0 {
		pan = 0
	} else if r.options.ImpulseTrackerWAV {
		panUnits := int(math.Round(pan * 32))
		room := min(32+panUnits, 32-panUnits)
		panUnits += (room * int(math.Floor(panMotion))) >> 5
		pan = float64((panUnits*int(r.module.Separation>>1))>>6) / 32
	} else {
		pan += panMotion / 32 * (1 - math.Abs(pan))
		pan *= float64(r.module.Separation) / 128
	}
	pan = min(1, max(-1, pan))
	gain = min(1, max(0, gain))
	if gain != voice.outputGain {
		voice.outputGain = gain
		if err := ctx.Emit(voice.id, synth.SetGainAt(ctx.Frame(), gain)); err != nil {
			return err
		}
	}
	if pan != voice.outputPan {
		voice.outputPan = pan
		if err := ctx.Emit(voice.id, synth.SetPanAt(ctx.Frame(), pan)); err != nil {
			return err
		}
	}
	if r.options.ImpulseTrackerWAV {
		if frequency >= math.MaxInt32/2 {
			return r.voiceAction(ctx, voice, noteCut)
		}
		delta := (uint64(math.Round(frequency)) << 16) / uint64(ctx.RateHz())
		frequency = float64(max(1, delta)) * float64(ctx.RateHz()) / 65536
	}
	if frequency != voice.outputFrequency {
		voice.outputFrequency = frequency
		return ctx.Emit(voice.id, synth.SetPitchAt(ctx.Frame(), synth.Pitch{
			Kind: synth.PitchSampleStep, Value: frequency / float64(ctx.RateHz()),
		}))
	}
	return nil
}
