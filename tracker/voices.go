package tracker

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp"
	"github.com/BeatGlow/audio/synth"
)

type voiceSlot[T audio.Sample] struct {
	voice   synth.Voice[T]
	id      VoiceID
	channel ChannelID
	origin  int64
}

func (p *Player[T]) foregroundVoice(channel ChannelID) (VoiceID, bool) {
	id, ok := p.foreground[channel]
	return id, ok
}

func (p *Player[T]) voicePresent(id VoiceID) bool {
	return p.voiceIndex(id) >= 0
}

func (p *Player[T]) voiceRunningBackward(id VoiceID) bool {
	index := p.voiceIndex(id)
	if index < 0 {
		return false
	}
	voice, ok := p.slots[index].voice.(interface{ RunningBackward() bool })
	return ok && voice.RunningBackward()
}

func (p *Player[T]) voiceIndex(id VoiceID) int {
	for i, slot := range p.slots {
		if slot.voice != nil && slot.id == id {
			return i
		}
	}
	return -1
}

func (p *Player[T]) freeIndex() int {
	for i, slot := range p.slots {
		if slot.voice == nil {
			return i
		}
	}
	if len(p.slots) < p.config.VoiceLimit {
		return len(p.slots)
	}
	return -1
}

func (p *Player[T]) startVoice(
	channel ChannelID, instrument InstrumentID, trigger synth.Trigger, prior PriorVoice,
) (VoiceID, error) {
	if uint64(channel) >= uint64(p.config.Channels) {
		return 0, errors.New("tracker: channel is out of range")
	}
	patch, ok := p.config.Instruments[instrument]
	if !ok {
		return 0, fmt.Errorf("tracker: unknown instrument %d", instrument)
	}
	if prior > KeepPrior {
		return 0, errors.New("tracker: invalid prior voice action")
	}
	if p.lastVoiceID == VoiceID(math.MaxUint32) {
		return 0, errors.New("tracker: voice ID space exhausted")
	}
	old := p.voiceIndex(p.foreground[channel])
	next := p.freeIndex()
	if old >= 0 && prior == CutPrior {
		next = old
	}
	if next < 0 {
		return 0, errors.New("tracker: voice limit reached")
	}

	voice, err := patch.NewVoice(p.format.Clone())
	if err != nil {
		return 0, fmt.Errorf("tracker: create voice: %w", err)
	}
	if voice == nil || !p.format.Equal(voice.PCMFormat()) {
		return 0, fmt.Errorf("%w: tracker voice must match the player", audio.ErrFormat)
	}
	if err := voice.Schedule(synth.VoiceEvent{
		Frame:   0,
		Control: trigger,
	}); err != nil {
		return 0, fmt.Errorf("tracker: trigger voice: %w", err)
	}
	if old >= 0 && prior != KeepPrior {
		slot := &p.slots[old]
		at := p.frame - slot.origin
		event := synth.ReleaseAt(at)
		if prior == CutPrior {
			event = synth.CutAt(at)
		}
		if err := slot.voice.Schedule(event); err != nil {
			return 0, fmt.Errorf("tracker: replace voice %d: %w", slot.id, err)
		}
	}
	p.lastVoiceID++
	slot := voiceSlot[T]{
		voice:   voice,
		id:      p.lastVoiceID,
		channel: channel,
		origin:  p.frame,
	}
	if next == len(p.slots) {
		p.slots = append(p.slots, slot)
	} else {
		p.slots[next] = slot
	}
	p.foreground[channel] = slot.id
	return slot.id, nil
}

func (p *Player[T]) emit(id VoiceID, event synth.VoiceEvent) error {
	index := p.voiceIndex(id)
	if index < 0 {
		return fmt.Errorf("tracker: voice %d is retired or unknown", id)
	}
	slot := &p.slots[index]
	event.Frame -= slot.origin
	if err := slot.voice.Schedule(event); err != nil {
		return fmt.Errorf("tracker: schedule voice %d: %w", id, err)
	}
	if _, cut := event.Control.(synth.Cut); cut {
		p.retire(index)
	}
	return nil
}

func (p *Player[T]) retire(index int) {
	slot := &p.slots[index]
	if p.foreground[slot.channel] == slot.id {
		delete(p.foreground, slot.channel)
	}
	*slot = voiceSlot[T]{}
}

func (p *Player[T]) clearVoices() {
	clear(p.slots)
	p.slots = p.slots[:0]
	clear(p.foreground)
	p.clickTail = [2]float64{}
}

func (p *Player[T]) cutAll() error {
	for _, slot := range p.slots {
		if slot.voice == nil || p.frame-slot.origin == math.MaxInt64 {
			continue
		}
		if err := slot.voice.Schedule(synth.CutAt(p.frame - slot.origin)); err != nil {
			return fmt.Errorf("tracker: end voice %d: %w", slot.id, err)
		}
	}
	p.clearVoices()
	return nil
}

func (p *Player[T]) renderBlock(dst audio.Buffer[T], start, frames int) error {
	if dst != nil {
		p.mix.Reset()
	}
	p.renderClickTail(frames, dst != nil)
	for i, slot := range p.slots {
		if slot.voice == nil {
			continue
		}
		n, err := p.readVoice(slot.voice, frames)
		eof := errors.Is(err, io.EOF)
		if err != nil && !eof {
			return fmt.Errorf("tracker: read voice %d: %w", slot.id, err)
		}
		if dst != nil {
			p.mix.Add(p.input, n)
		}
		if eof || !slot.voice.Active() {
			if voice, ok := slot.voice.(interface{ TakeSampleEndTail() [2]float64 }); ok {
				for ch, value := range voice.TakeSampleEndTail() {
					p.clickTail[ch] += value
				}
			}
			p.retire(i)
		}
	}
	if dst == nil {
		return nil
	}
	for ch, plane := range dst {
		p.writeView[ch] = plane[start : start+frames : start+frames]
	}
	if p.config.WrapWAVMixAccumulator {
		p.mix.Wrap(4, frames)
	}
	if gain := p.config.MixGain; gain != 0 && gain < 1 {
		p.mix.Scale(gain, frames)
	}
	p.mix.Render(p.writeView, frames)
	return nil
}

func (p *Player[T]) readVoice(voice synth.Voice[T], frames int) (int, error) {
	for filled := 0; ; {
		for ch, plane := range p.input {
			p.readView[ch] = plane[filled:frames:frames]
		}
		n, err := voice.ReadFrames(p.readView)
		if n < 0 || n > frames-filled {
			return filled, errors.New("tracker: invalid voice frame count")
		}
		filled += n
		if err != nil || filled == frames {
			return filled, err
		}
		if n == 0 {
			return filled, io.ErrNoProgress
		}
	}
}

func (p *Player[T]) renderClickTail(frames int, mix bool) {
	// Decay the tail during seeks as well so the resumed PCM is independent
	// of the read size and how the player reached the current frame.
	for ch, value := range p.clickTail {
		for i := 0; i < frames && value != 0; i++ {
			if mix {
				p.mix.AddNormalized(ch, i, value)
			}
			value *= dsp.TrackerClickDecay
			if math.Abs(value) < 1.0/(1<<24) {
				value = 0
			}
		}
		p.clickTail[ch] = value
	}
}
