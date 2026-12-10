package it

import (
	"math"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"

	"github.com/BeatGlow/audio/media/sequencer/internal/module"
)

const instrumentVoiceLimit = 256

const (
	noteCut = iota
	_
	noteRelease
	noteFade
)

type envelopeState struct {
	tick, nextTick, point int
	value, delta          int
	held                  float64
	enabled               bool
}

type wavMixerSlot struct {
	id     sequencer.VoiceID
	volume uint8
}
type voiceState struct {
	wavSlot                                int
	id                                     sequencer.VoiceID
	channel                                int
	instrument                             *Instrument
	note, sample, action, vibratoPhase     uint8
	fade, vibratoDepth                     int
	released, fading                       bool
	envelopes                              [3]envelopeState
	gain, pan                              float64
	randomVolume                           float64
	instrumentVolume                       uint8
	nativeNoteVolume                       int
	baseFrequency                          float64
	nativeVolume, nativeChannelVolume      int
	outputGain, outputPan, outputFrequency float64
	cutoff, resonance                      uint8
	surround, outputSurround               bool
	outputFilter                           synth.PCMFilter
}

func (r *Replay[T]) trigger(
	ctx *sequencer.TickContext, index int, trigger synth.Trigger,
	instrument *Instrument, sample, note uint8, pan float64, replace, skipVariation bool,
) error {
	state := &r.channels[index]
	old := &state.voice
	if replace && instrument != nil && r.wavClips != nil {
		// Select the new loop using the old note-off flag. Instrument
		// initialization clears that flag without changing the mixer's loop.
		event := r.wavClips[sample-1].SwapTrackerClipAt(ctx.Frame(), !old.released)
		if err := ctx.Emit(old.id, event); err != nil {
			return err
		}
		old.sample, old.vibratoDepth = sample, 0
		r.setVoiceInstrument(state, old, instrument, note, &r.lastCarry)
		state.pendingVariation = true
		return nil
	}
	previous := *old
	if !ctx.VoicePresent(previous.id) || previous.instrument != instrument {
		previous.id = 0
	}
	if !replace {
		r.lastCarry = previous
	}
	if instrument != nil && !replace {
		if err := r.checkDuplicates(ctx, index, instrument, sample, note); err != nil {
			return err
		}
	}
	missing := sample == 0 || int(sample) > len(r.module.Samples) || r.module.Samples[sample-1].PCM.Frames() == 0
	continues := old.action != noteCut
	if continues && r.options.ImpulseTrackerWAV && old.id != 0 {
		continues = old.nativeNoteVolume != 0 && old.nativeChannelVolume != 0 &&
			old.sampleVolume(&r.module.Samples[old.sample-1]) != 0
	}
	prior := sequencer.CutPrior
	// A new note can keep an old cut ramp or a voice already detached
	// by an earlier note with a missing sample.
	if !replace && (r.options.ImpulseTrackerWAV || old.id == 0) {
		prior = sequencer.KeepPrior
	}
	if !replace && ctx.VoicePresent(old.id) && !continues && (r.options.ImpulseTrackerWAV || missing) {
		if err := r.voiceAction(ctx, old, noteCut); err != nil {
			return err
		}
	}
	if !replace && ctx.VoicePresent(old.id) && continues {
		if err := r.voiceAction(ctx, old, old.action); err != nil {
			return err
		}
		// Tick effects such as vibrato and tremolo belong to the host
		// channel. Detached voices keep their own envelopes and auto-vibrato.
		old.nativeVolume = old.nativeNoteVolume
		r.tails = append(r.tails, *old)
		prior = sequencer.KeepPrior
	}
	if missing {
		// The new note is silent. The previous note has already applied
		// its New Note Action and can continue as a detached voice.
		state.voice = voiceState{}
		return nil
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
	ch := sequencer.ChannelID(index)
	id, err := ctx.StartVoice(ch, sequencer.InstrumentID(sample), trigger, prior)
	if err != nil {
		return err
	}
	voice := voiceState{
		id: id, channel: index, instrument: instrument, sample: sample, note: note, fade: 1024,
		outputGain: trigger.Gain, outputPan: pan, outputFrequency: trigger.Pitch.Value * float64(ctx.RateHz()),
		outputFilter: synth.PCMFilter{Cutoff: 127, Envelope: 255},
	}
	if r.options.ImpulseTrackerWAV {
		voice.wavSlot = r.occupyMixerSlot(ctx, index, id)
	}
	if replace {
		previous.id = 0
	}
	r.setVoiceInstrument(state, &voice, instrument, note, &previous)
	if instrument != nil {
		state.pendingVariation = replace
		if !replace && !skipVariation {
			r.applyInstrumentVariation(state, &voice)
		}
	}
	if instrument != nil && !state.explicitPan && r.module.Flags&1 != 0 {
		pan = state.pan * float64(r.module.Separation) / 128
	}
	voice.outputPan = pan
	if replace && previous.released {
		if instrument == nil {
			voice.released = true
		}
		if err := ctx.Emit(id, synth.ReleaseAt(ctx.Frame())); err != nil {
			return err
		}
	}
	state.voice = voice
	return ctx.Emit(id, synth.SetPanAt(ctx.Frame(), pan))
}

func (r *Replay[T]) retriggerVoice(ctx *sequencer.TickContext, channel int) error {
	ch := sequencer.ChannelID(channel)
	if !r.options.ImpulseTrackerWAV {
		return module.Emit(ctx, ch, synth.RetriggerAt(ctx.Frame(), 0, false))
	}
	state := &r.channels[channel]
	voice := &state.voice
	if voice.id == 0 {
		return nil
	}
	// The WAV driver ramps out the old cursor while the restarted cursor
	// ramps in. The tracker instrument and envelope state continue.
	old := voice.id
	frequency := r.sourceRate(state.period)
	trigger := synth.Trigger{
		Pitch: synth.Pitch{Kind: synth.PitchSampleStep, Value: frequency / float64(ctx.RateHz())},
		Gain:  voice.outputGain,
	}
	id, err := ctx.StartVoice(ch, sequencer.InstrumentID(voice.sample), trigger, sequencer.KeepPrior)
	if err != nil {
		return err
	}
	if err := ctx.Emit(old, synth.VoiceEvent{Frame: ctx.Frame(), Control: synth.PCMTrackerCut{}}); err != nil {
		return err
	}
	volumeSlot := voice.wavSlot
	voice.wavSlot = r.occupyMixerSlot(ctx, channel, id)
	if volumeSlot >= 0 && voice.wavSlot >= 0 {
		r.wavSlots[voice.wavSlot].volume = r.wavSlots[volumeSlot].volume
	}
	voice.id = id
	voice.outputFrequency, voice.outputPan, voice.outputSurround = frequency, 0, false
	voice.outputFilter = synth.PCMFilter{Cutoff: 127, Envelope: 255}
	if voice.released {
		return ctx.Emit(id, synth.ReleaseAt(ctx.Frame()))
	}
	return nil
}

func (r *Replay[T]) occupyMixerSlot(ctx *sequencer.TickContext, channel int, id sequencer.VoiceID) int {
	slot := channel
	if r.module.Flags&4 != 0 {
		slot = -1
		for i := range r.wavSlots {
			if !ctx.VoicePresent(r.wavSlots[i].id) {
				slot = i
				break
			}
		}
	}
	if slot >= 0 {
		// The previous final volume survives allocation. A row macro can
		// read it before the new voice's first mixer update.
		r.wavSlots[slot].id = id
	}
	r.channels[channel].wavSlot = slot
	return slot
}

func (r *Replay[T]) setVoiceInstrument(state *channelState, voice *voiceState, instrument *Instrument, note uint8, old *voiceState) {
	voice.instrument, voice.note, voice.fade = instrument, note, 1024
	voice.fading, voice.released = false, false
	voice.envelopes = [3]envelopeState{}
	voice.envelopes[0].held, voice.randomVolume = 64, 1
	if instrument != nil {
		voice.action = min(instrument.NewNoteAction, noteFade)
		voice.instrumentVolume = instrument.GlobalVolume
		if instrument.FilterCutoff&128 != 0 {
			state.cutoff = instrument.FilterCutoff & 127
		}
		if instrument.FilterResonance&128 != 0 {
			state.resonance = instrument.FilterResonance & 127
		}
		if !state.surround && !state.explicitPan {
			pitchPan := (int(note) - int(instrument.PitchPanCenter)) * int(instrument.PitchPanSeparation) >> 3
			state.pan = min(1, max(-1, state.pan+float64(pitchPan)/32))
		}
		for i, env := range []*Envelope{&instrument.VolumeEnvelope, &instrument.PanEnvelope, &instrument.PitchEnvelope} {
			if env.Flags&8 != 0 && old != nil && old.id != 0 && old.envelopes[i].point < len(env.Points) {
				voice.envelopes[i] = old.envelopes[i]
			}
			voice.envelopes[i].enabled = env.Flags&1 != 0
		}
	}
}

func (r *Replay[T]) applyInstrumentVariation(state *channelState, voice *voiceState) {
	state.pendingVariation = false
	instrument := voice.instrument
	if instrument == nil {
		return
	}
	volumeRand, panRand := int(int8(r.random())), int(int8(r.random()))
	if instrument.RandomVolume != 0 {
		sampleVolume := int(r.module.Samples[voice.sample-1].GlobalVolume) * int(instrument.GlobalVolume) / 64
		if sampleVolume > 0 {
			delta := (int(instrument.RandomVolume)*volumeRand)>>6 + 1
			scaled := min(128, max(0, sampleVolume+delta*sampleVolume/199))
			voice.randomVolume = float64(scaled) / float64(sampleVolume)
		}
	}
	if !state.surround && !state.explicitPan {
		randomPan := int(instrument.RandomPan) * panRand >> 7
		state.pan = min(1, max(-1, state.pan+float64(randomPan)/32))
	}
}

func (r *Replay[T]) pruneTails(ctx *sequencer.TickContext) {
	live := r.tails[:0]
	for _, voice := range r.tails {
		if ctx.VoicePresent(voice.id) {
			live = append(live, voice)
		}
	}
	r.tails = live
}

func (r *Replay[T]) checkDuplicates(ctx *sequencer.TickContext, channel int, inst *Instrument, sample, note uint8) error {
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

func (r *Replay[T]) voiceAction(ctx *sequencer.TickContext, voice *voiceState, action uint8) error {
	if voice.id == 0 || !ctx.VoicePresent(voice.id) {
		return nil
	}
	switch action {
	case noteCut:
		event := synth.CutAt(ctx.Frame())
		if r.options.ImpulseTrackerWAV {
			event.Control = synth.PCMTrackerCut{}
			r.cutVoices = append(r.cutVoices, *voice)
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

func (r *Replay[T]) advanceCutVoices(ctx *sequencer.TickContext) error {
	// A cut does not retire the native slot until after it updates its
	// envelopes and mixer registers for the current tick.
	for i := range r.cutVoices {
		voice := &r.cutVoices[i]
		volume, frequency := float64(64), voice.baseFrequency
		if instrument := voice.instrument; instrument != nil {
			volume, _ = voice.envelopes[0].step(&instrument.VolumeEnvelope, voice.released)
			voice.envelopes[1].step(&instrument.PanEnvelope, voice.released)
			pitch, _ := voice.envelopes[2].step(&instrument.PitchEnvelope, voice.released)
			if instrument.PitchEnvelope.Flags&128 == 0 && frequency > 0 {
				frequency = r.linearModulation(frequency, math.Floor(pitch*32))
			}
		}
		if frequency > 0 {
			frequency = r.autoVibrato(voice, &r.module.Samples[voice.sample-1], frequency)
			delta := (uint64(math.Round(frequency)) << 16) / uint64(ctx.RateHz())
			if err := ctx.Emit(voice.id, synth.SetPitchAt(ctx.Frame(), synth.Pitch{
				Kind: synth.PitchSampleStep, Value: float64(max(1, delta)) / 65536,
			})); err != nil {
				return err
			}
		}
		if voice.id == r.lastCarry.id {
			r.lastCarry = *voice
		}
		r.updateWAVVolume(voice, &r.module.Samples[voice.sample-1], volume)
	}
	return nil
}

func (e *envelopeState) step(curve *Envelope, released bool) (float64, bool) {
	if !e.enabled || len(curve.Points) == 0 {
		return e.held, false
	}
	if e.tick < e.nextTick {
		e.tick++
		e.value += e.delta
		e.held = float64(e.value) / 65536
		return e.held, false
	}
	points := curve.Points
	node := points[e.point]
	e.value = int(node.Value) << 16
	e.held = float64(node.Value)
	next := e.point + 1

	loop, loopStart, loopEnd := curve.Flags&2 != 0, curve.LoopStart, curve.LoopEnd
	if curve.Flags&4 != 0 && !released {
		loop, loopStart, loopEnd = true, curve.SustainStart, curve.SustainEnd
	}
	if loop && next > int(loopEnd) {
		e.point = int(loopStart)
		e.tick, e.nextTick = points[e.point].Tick, points[e.point].Tick
		return e.held, false
	}
	if next >= len(points) {
		e.enabled = false
		return e.held, true
	}

	nextNode := points[next]
	e.nextTick, e.tick = nextNode.Tick, node.Tick+1
	e.delta = ((int(nextNode.Value) - int(node.Value)) << 16) / max(1, nextNode.Tick-node.Tick)
	e.point = next
	return e.held, false
}

func (r *Replay[T]) instrumentControl(ctx *sequencer.TickContext, channel int, command uint8) error {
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

func (r *Replay[T]) advanceVoice(ctx *sequencer.TickContext, voice *voiceState, gain, pan, frequency float64) error {
	if voice.id == 0 || !ctx.VoicePresent(voice.id) {
		return nil
	}
	filter := synth.PCMFilter{Cutoff: voice.cutoff, Resonance: voice.resonance, Envelope: 255}
	volume := float64(64)
	var panMotion float64
	if instrument := voice.instrument; instrument != nil {
		var finished bool
		volume, finished = voice.envelopes[0].step(&instrument.VolumeEnvelope, voice.released)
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
			frequency = r.linearModulation(frequency, math.Floor(pitch*32))
		} else if len(instrument.PitchEnvelope.Points) != 0 {
			filter.Envelope = uint8(min(255, max(0, int(pitch*4+128))))
		}
	}
	sample := &r.module.Samples[voice.sample-1]
	if r.options.ImpulseTrackerWAV {
		register := r.updateWAVVolume(voice, sample, volume)
		gain = float64(register) * float64(min(r.module.MixVolume, 128)) / (32768 * 128)
	}
	frequency = r.autoVibrato(voice, sample, frequency)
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
	if voice.id == r.lastCarry.id {
		r.lastCarry = *voice
	}
	if frequency != voice.outputFrequency {
		voice.outputFrequency = frequency
		return ctx.Emit(voice.id, synth.SetPitchAt(ctx.Frame(), synth.Pitch{
			Kind: synth.PitchSampleStep, Value: frequency / float64(ctx.RateHz()),
		}))
	}
	return nil
}

func (voice *voiceState) sampleVolume(sample *Sample) int {
	value := 2 * int(sample.GlobalVolume)
	if voice.instrument != nil {
		value = value * int(min(voice.instrumentVolume, 128)) >> 7
		value = int(math.Round(float64(value) * voice.randomVolume))
	}
	return value
}

func (r *Replay[T]) updateWAVVolume(voice *voiceState, sample *Sample, envelope float64) int {
	sampleVolume := voice.sampleVolume(sample)
	volume := voice.nativeVolume * voice.nativeChannelVolume
	if voice.instrument != nil {
		volume = volume * voice.fade >> 7
		volume = volume * sampleVolume >> 7
		level := int(min(64, max(0, envelope)) * 256)
		volume = volume * level >> 14
	} else {
		volume = volume * sampleVolume >> 4
	}
	volume = volume * r.globalVolume >> 7
	if voice.wavSlot >= 0 && r.wavSlots[voice.wavSlot].id == voice.id {
		r.wavSlots[voice.wavSlot].volume = uint8(volume >> 8)
	}
	return volume
}

func (r *Replay[T]) autoVibrato(voice *voiceState, sample *Sample, frequency float64) float64 {
	if sample.VibratoDepth != 0 && sample.VibratoSpeed != 0 {
		voice.vibratoDepth = min(int(sample.VibratoDepth)<<8, voice.vibratoDepth+int(sample.VibratoRate))
		voice.vibratoPhase += sample.VibratoSpeed
		delta := (r.wave(sample.VibratoType&3, voice.vibratoPhase) * (voice.vibratoDepth >> 8)) >> 6
		frequency = r.linearModulation(frequency, float64(delta))
	}
	return frequency
}
