package synth

import (
	"errors"
	"time"

	"github.com/BeatGlow/audio"
)

// Envelope configures independently initialized modulation for each voice.
type Envelope interface {
	// NewState creates modulation state for one voice at rateHz.
	NewState(rateHz int) (EnvelopeState, error)
}

// EnvelopeState evaluates a note's modulation in voice-local output frames.
type EnvelopeState interface {
	// NoteOn starts modulation at frame.
	NoteOn(frame int64)
	// NoteOff starts release at frame.
	NoteOff(frame int64)
	// FillValues writes one value per frame, starting at firstFrame.
	FillValues(firstFrame int64, dst []float64)
}

// TickEnvelopeState receives each tick after its first-frame note controls.
type TickEnvelopeState interface {
	EnvelopeState
	// AdvanceTick advances modulation for the half-open interval [firstFrame, endFrame).
	AdvanceTick(firstFrame, endFrame int64)
}

// FiniteEnvelopeState reports when a released volume envelope can be retired.
// It reports whether the voice can stop before rendering the given frame.
type FiniteEnvelopeState interface {
	EnvelopeState
	Finished(frame int64) bool
}

// TickVoice accepts voice-local tick intervals with an exclusive end.
type TickVoice[T audio.Sample] interface {
	Voice[T]
	ScheduleTick(firstFrame, endFrame int64) error
}

// ADSR describes a linear attack, decay, sustain, and release volume envelope.
type ADSR struct {
	Attack  time.Duration
	Decay   time.Duration
	Sustain float64
	Release time.Duration
}

// NewADSR validates and returns an ADSR envelope.
func NewADSR(attack, decay time.Duration, sustain float64, release time.Duration) (ADSR, error) {
	a := ADSR{
		Attack:  attack,
		Decay:   decay,
		Sustain: sustain,
		Release: release,
	}
	return a, a.validate()
}

func (a ADSR) validate() error {
	if a.Attack < 0 || a.Decay < 0 || a.Release < 0 || !(a.Sustain >= 0 && a.Sustain <= 1) {
		return errors.New("ADSR requires nonnegative durations and sustain in [0, 1]")
	}
	return nil
}

// NewState converts each stage duration to whole frames, rounding down.
func (a ADSR) NewState(rateHz int) (EnvelopeState, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	attack, attackOK := audio.FrameAt(a.Attack, rateHz)
	decay, decayOK := audio.FrameAt(a.Decay, rateHz)
	release, releaseOK := audio.FrameAt(a.Release, rateHz)
	if !attackOK || !decayOK || !releaseOK {
		return nil, errors.New("ADSR rate or duration is outside the frame range")
	}
	return &adsrState{
		attack:  attack,
		decay:   decay,
		sustain: a.Sustain,
		release: release,
	}, nil
}

type adsrState struct {
	attack, decay, release int64
	sustain                float64
	on, off                int64
	levelAtRelease         float64
	started, released      bool
}

func (s *adsrState) NoteOn(frame int64) {
	s.on, s.started, s.released = frame, true, false
}

func (s *adsrState) NoteOff(frame int64) {
	if s.started && !s.released {
		s.levelAtRelease = s.level(frame)
		s.off, s.released = frame, true
	}
}

func (s *adsrState) FillValues(firstFrame int64, dst []float64) {
	for i := range dst {
		dst[i] = s.level(firstFrame + int64(i))
	}
}

func (s *adsrState) Finished(frame int64) bool {
	return s.released && (s.levelAtRelease == 0 || frame-s.off >= s.release)
}

func (s *adsrState) level(frame int64) float64 {
	if !s.started || frame < s.on {
		return 0
	}
	if s.released && frame >= s.off {
		if s.Finished(frame) {
			return 0
		}
		return s.levelAtRelease * (1 - float64(frame-s.off)/float64(s.release))
	}
	age := frame - s.on
	if age < s.attack {
		return float64(age) / float64(s.attack)
	}
	age -= s.attack
	if age < s.decay {
		return 1 - (1-s.sustain)*float64(age)/float64(s.decay)
	}
	return s.sustain
}
