package synth

import (
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/pcm"
)

// FM is a two-operator sine instrument. The modulator adds phase to the
// carrier in radians. Both operators run at a ratio of the triggered pitch.
type FM[T audio.Sample] struct {
	CarrierRatio    float64
	ModulatorRatio  float64
	ModulationIndex float64
	Envelope        Envelope
}

// NewVoice creates an idle FM voice with mono or front-stereo output. The
// ratios must be finite and positive, and the modulation index must be
// finite and nonnegative. Both operator frequencies must stay below Nyquist.
// With a nil envelope, Release stops the voice immediately.
func (f FM[T]) NewVoice(format pcm.Format) (Voice[T], error) {
	if !positiveFinite(f.CarrierRatio) || !positiveFinite(f.ModulatorRatio) {
		return nil, errors.New("FM operator ratios must be finite and positive")
	}
	if !(f.ModulationIndex >= 0) || math.IsInf(f.ModulationIndex, 0) {
		return nil, errors.New("FM modulation index must be finite and nonnegative")
	}
	voice, err := newSineVoice[T](format)
	if err != nil {
		return nil, err
	}
	state := &fmState{
		carrierRatio: f.CarrierRatio, modulatorRatio: f.ModulatorRatio, index: f.ModulationIndex,
	}
	if f.Envelope != nil {
		state.envelope, err = f.Envelope.NewState(format.RateHz)
		if err != nil {
			return nil, fmt.Errorf("create FM envelope: %w", err)
		}
		if state.envelope == nil {
			return nil, errors.New("FM envelope returned no state")
		}
		state.tick, _ = state.envelope.(TickEnvelopeState)
		state.finite, _ = state.envelope.(FiniteEnvelopeState)
	}
	voice.fm = state
	return &fmVoice[T]{sineVoice: voice}, nil
}

type fmVoice[T audio.Sample] struct {
	*sineVoice[T]
}

// ScheduleTick queues a voice-local tick for the FM volume envelope.
func (v *fmVoice[T]) ScheduleTick(firstFrame, endFrame int64) error {
	if err := v.timeline.validateFrame(firstFrame); err != nil {
		return err
	}
	if endFrame <= firstFrame || firstFrame < v.fm.lastTickEnd {
		return errors.New("FM voice ticks must be positive and nonoverlapping")
	}
	v.fm.lastTickEnd = endFrame
	if v.fm.tick != nil {
		v.timeline.enqueue(VoiceEvent{Frame: firstFrame, Control: scheduledTick{end: endFrame}})
	}
	return nil
}

type fmState struct {
	carrierRatio, modulatorRatio, index float64
	phase, step                         uint64

	envelope             EnvelopeState
	tick                 TickEnvelopeState
	finite               FiniteEnvelopeState
	tickEnd, lastTickEnd int64
	held                 bool
	level                [1]float64
}

func (f *fmState) noteOn(frame int64) {
	f.held = true
	if f.envelope != nil {
		f.envelope.NoteOn(frame)
	}
}

func (f *fmState) finished(frame int64) bool {
	return !f.held && f.finite != nil && f.finite.Finished(frame)
}

func (f *fmState) sample(carrierPhase uint64, frame int64) float64 {
	level := 1.0
	if f.envelope != nil {
		f.level[0] = 1
		f.envelope.FillValues(frame, f.level[:])
		level = f.level[0]
		if math.IsNaN(level) || math.IsInf(level, 0) {
			level = 0
		}
		level = max(0, min(1, level))
	}
	modulation := f.index * math.Sin(float64(f.phase)*phaseToRadians)
	f.phase += f.step
	return level * math.Sin(float64(carrierPhase)*phaseToRadians+modulation)
}
