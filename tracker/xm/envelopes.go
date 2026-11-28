package xm

import (
	"math"
	"sort"

	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
)

const (
	fullFadeout  = 32768
	fullEnvelope = 64 * 256
	maxVoiceGain = 64 * 64 * fullFadeout * fullEnvelope
)

type nativeEnvelope struct {
	curve          *Envelope
	tick, point    int
	level, delta   int
	sustainReached bool
}

func (s *channelState) resetInstrumentEnvelopes() {
	s.fade, s.released = fullFadeout, false
	s.retriggerCounter = 0
	s.panEnvelope = nativeEnvelope{tick: -1, level: 32 * 256}
	s.volumeEnv = nativeEnvelope{tick: -1, level: fullEnvelope}
	s.autoPhase, s.autoAmplitude, s.autoSweep = 0, 0, 0
	if instrument := s.playingInstrument; instrument != nil {
		if instrument.Pan.Flags&1 != 0 {
			s.panEnvelope.curve = &instrument.Pan
		}
		if instrument.Volume.Flags&1 != 0 {
			s.volumeEnv.curve = &instrument.Volume
			s.volumeEnv.level = instrument.Volume.Points[0].Value * 256
		}
		depth := int(instrument.VibratoDepth) << 8
		if speed := int(instrument.VibratoSweep); speed != 0 {
			s.autoSweep = depth / speed
		} else {
			s.autoAmplitude = depth
		}
	}
}

func (e *nativeEnvelope) advance(released bool) int {
	if e.curve == nil {
		return e.level
	}
	// FastTracker 2 leaves a pan envelope frozen when key-off follows
	// the sustain point. A key-off before that point lets it run.
	if e.sustainReached {
		return e.level
	}
	e.tick++
	curve := e.curve
	if e.point == len(curve.Points) || e.tick != curve.Points[e.point].Tick {
		e.level += e.delta
		return e.level
	}
	index := e.point
	if curve.Flags&4 != 0 && index == int(curve.LoopEnd) &&
		(curve.Flags&2 == 0 || index != int(curve.Sustain) || !released) {
		index = int(curve.LoopStart)
		e.tick = curve.Points[index].Tick
	}
	point := curve.Points[index]
	e.level, e.delta, e.point = point.Value*256, 0, index+1
	if curve.Flags&2 != 0 && index == int(curve.Sustain) && !released {
		e.sustainReached = true
	} else if e.point < len(curve.Points) {
		next := curve.Points[e.point]
		if width := next.Tick - point.Tick; width > 0 {
			e.delta = (next.Value - point.Value) * 256 / width
		}
	}
	return e.level
}

func (e *nativeEnvelope) releaseSustain() {
	if !e.sustainReached {
		return
	}
	e.point = int(e.curve.Sustain)
	e.tick = e.curve.Points[e.point].Tick - 1
	e.sustainReached = false
}

func (r *Replay[T]) trackGain(state *channelState, level int) int64 {
	return int64(state.playbackVolume*r.globalVolume*state.fade) * int64(level)
}

func normalizedPan(pan int) float64 { return float64(pan-128) / 128 }

func (r *Replay[T]) updateLevels(ctx *tracker.TickContext, index int) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	if state.released && state.playingInstrument != nil {
		state.fade = max(0, state.fade-state.playingInstrument.Fadeout)
	}
	gain := r.trackGain(state, state.volumeEnv.advance(state.released))
	if state.gain != gain {
		state.gain = gain
		if err := module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), float64(gain)/maxVoiceGain)); err != nil {
			return err
		}
	}
	pan := state.pan
	if level := state.panEnvelope.advance(state.released); level != 32*256 {
		room := min(pan, 256-pan)
		// The native 8-bit pan register wraps on the full-right edge.
		pan = int(uint8(pan + ((level-32*256)*room)>>13))
	}
	if state.mixedPan != pan {
		state.mixedPan = pan
		if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), normalizedPan(pan))); err != nil {
			return err
		}
	}
	if period := state.instrumentPeriod(); period != state.playbackPeriod {
		state.playbackPeriod = period
		return module.SetSourceRate(ctx, ch, r.sourceRate(period, ctx.RateHz()))
	}
	return nil
}

func (s *channelState) instrumentPeriod() int {
	instrument := s.playingInstrument
	if instrument == nil || instrument.VibratoDepth == 0 || s.outputPeriod == 0 {
		return s.outputPeriod
	}
	amp := s.autoAmplitude
	if s.autoSweep != 0 {
		amp = s.autoSweep
		if !s.released {
			amp += s.autoAmplitude
			if amp>>8 > int(instrument.VibratoDepth) {
				amp, s.autoSweep = int(instrument.VibratoDepth)<<8, 0
			}
			s.autoAmplitude = amp
		}
	}
	s.autoPhase += instrument.VibratoRate
	phase := int(s.autoPhase)
	var value int
	switch instrument.VibratoType {
	case 1:
		value = -64
		if phase > 127 {
			value = 64
		}
	case 2:
		value = ((phase/2 + 64) & 127) - 64
	case 3:
		value = ((64 - phase/2) & 127) - 64
	default:
		value = int(math.Round(-64 * math.Sin(float64(phase)*math.Pi/128)))
	}
	period := int(uint16(s.outputPeriod + (value*int(int16(amp)))>>14))
	if period >= 32000 {
		return 0
	}
	return period
}

func (state *channelState) positionEnvelopes(tick int) {
	instrument := state.playingInstrument
	if instrument == nil {
		return
	}
	// FastTracker 2 checks the volume sustain flag before seeking pan.
	if instrument.Volume.Flags&2 != 0 && state.panEnvelope.curve != nil {
		state.panEnvelope.seek(tick)
	}
	if state.volumeEnv.curve != nil {
		state.volumeEnv.seek(tick)
	}
}

func (e *nativeEnvelope) seek(tick int) {
	points := e.curve.Points
	e.tick, e.sustainReached = tick-1, false
	e.point = sort.Search(len(points), func(i int) bool { return points[i].Tick >= tick })
	e.delta = 0
	if e.point == 0 || (e.point < len(points) && points[e.point].Tick == tick) {
		return
	}
	previous := points[e.point-1]
	e.level = previous.Value * 256
	if e.point < len(points) {
		next := points[e.point]
		e.delta = (next.Value - previous.Value) * 256 / (next.Tick - previous.Tick)
		e.level += e.delta * (e.tick - previous.Tick)
	}
}
