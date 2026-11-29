package main

import (
	"errors"

	"github.com/BeatGlow/audio/synth"
)

// panSlew eases the arrangement's tick-based stereo changes over 10 ms.
type panSlew struct{ synth.PointEnvelope }

func (p panSlew) NewState(rate int) (synth.EnvelopeState, error) {
	state, err := p.PointEnvelope.NewState(rate)
	if err != nil {
		return nil, err
	}
	tick, ok := state.(synth.TickEnvelopeState)
	if !ok {
		return nil, errors.New("pan point envelope does not advance on ticks")
	}
	return &panState{
		source:     tick,
		rampFrames: int64(max(1, rate/100)),
	}, nil
}

type panState struct {
	source     synth.TickEnvelopeState
	rampFrames int64
	first, end int64
	from, to   float64
	sample     [1]float64
}

func (s *panState) NoteOn(frame int64) {
	s.source.NoteOn(frame)
	s.source.FillValues(frame, s.sample[:])
	s.from, s.to = s.sample[0], s.sample[0]
	s.first, s.end = frame, frame
}

func (s *panState) NoteOff(frame int64) { s.source.NoteOff(frame) }

func (s *panState) AdvanceTick(first, end int64) {
	current := s.level(first)
	s.source.AdvanceTick(first, end)
	s.source.FillValues(first, s.sample[:])
	s.from, s.to = current, s.sample[0]
	s.first, s.end = first, first+min(s.rampFrames, end-first)
}

func (s *panState) FillValues(first int64, dst []float64) {
	for i := range dst {
		dst[i] = s.level(first + int64(i))
	}
}

func (s *panState) level(frame int64) float64 {
	if frame >= s.end {
		return s.to
	}
	if frame <= s.first {
		return s.from
	}
	return s.from + (s.to-s.from)*float64(frame-s.first)/float64(s.end-s.first)
}
