package synth

import (
	"errors"
	"math"
	"slices"
	"sort"
)

// EnvelopePoint is a value at a zero-based envelope tick.
type EnvelopePoint struct {
	Tick  int
	Value float64
}

// EnvelopeLoop is an inclusive range on the envelope's tick timeline.
type EnvelopeLoop struct {
	StartTick int
	EndTick   int
}

// PointEnvelope describes a curve interpolated between points on a tick
// timeline. Each tick's value is held across its output frames.
type PointEnvelope struct {
	Points  []EnvelopePoint
	Sustain *EnvelopeLoop
	Loop    *EnvelopeLoop
}

// NewState snapshots the points and loops. Sustain takes precedence while
// the note is held. A normal loop remains enabled after release.
func (e PointEnvelope) NewState(rateHz int) (EnvelopeState, error) {
	if rateHz <= 0 || len(e.Points) == 0 || e.Points[0].Tick != 0 {
		return nil, errors.New("point envelope requires a positive rate and a point at tick zero")
	}
	for i, point := range e.Points {
		if math.IsNaN(point.Value) || math.IsInf(point.Value, 0) ||
			(i > 0 && point.Tick <= e.Points[i-1].Tick) {
			return nil, errors.New("point envelope requires finite values and increasing ticks")
		}
	}
	last := e.Points[len(e.Points)-1].Tick
	for _, loop := range []*EnvelopeLoop{e.Sustain, e.Loop} {
		if loop != nil && (loop.StartTick < 0 || loop.EndTick < loop.StartTick || loop.EndTick > last) {
			return nil, errors.New("point envelope loop runs outside the curve")
		}
	}
	state := &pointEnvelopeState{points: slices.Clone(e.Points)}
	if e.Sustain != nil {
		state.sustain, state.hasSustain = *e.Sustain, true
	}
	if e.Loop != nil {
		state.loop, state.hasLoop = *e.Loop, true
	}
	return state, nil
}

type pointEnvelopeState struct {
	points                      []EnvelopePoint
	sustain, loop               EnvelopeLoop
	hasSustain, hasLoop         bool
	started, released, advanced bool
	tick                        int
	value                       float64
}

func (s *pointEnvelopeState) NoteOn(_ int64) {
	s.started, s.released, s.advanced, s.tick = true, false, false, 0
	s.value = s.points[0].Value
}

func (s *pointEnvelopeState) NoteOff(_ int64) { s.released = true }

func (s *pointEnvelopeState) AdvanceTick(_, _ int64) {
	if !s.started {
		return
	}
	if s.advanced {
		loop, looping := s.loop, s.hasLoop
		if s.hasSustain && !s.released {
			loop, looping = s.sustain, true
		}
		if looping && s.tick == loop.EndTick {
			s.tick = loop.StartTick
		} else if s.tick < s.points[len(s.points)-1].Tick {
			s.tick++
		}
	}
	s.advanced = true
	s.value = s.valueAt(s.tick)
}

func (s *pointEnvelopeState) FillValues(_ int64, dst []float64) {
	for i := range dst {
		dst[i] = s.value
	}
}

func (s *pointEnvelopeState) Finished(_ int64) bool {
	last := s.points[len(s.points)-1].Tick
	return s.released && s.advanced && s.tick == last && s.value == 0 &&
		(!s.hasLoop || last > s.loop.EndTick)
}

func (s *pointEnvelopeState) valueAt(tick int) float64 {
	i := sort.Search(len(s.points), func(i int) bool { return s.points[i].Tick >= tick })
	next := s.points[i]
	if next.Tick == tick {
		return next.Value
	}
	prev := s.points[i-1]
	fraction := float64(tick-prev.Tick) / float64(next.Tick-prev.Tick)
	return (1-fraction)*prev.Value + fraction*next.Value
}
