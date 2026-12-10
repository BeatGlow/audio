package synth

import "math"

// cutOff ends a voice that another voice cuts through ExclusiveClass, as the
// region's OffMode says. OffModeFast is the short fade of wtCutSeconds;
// OffModeNormal is the plain release, which for an amplitude envelope egN
// is its own release stage; OffModeTime fades over OffTime, also when that
// is longer than the release (a voice that is already releasing is never
// lengthened). The fade time of the volume envelope is the time for 100 dB,
// as for the release.
func (v *wtVoice) cutOff(pos int64) {
	switch r := v.r; r.OffMode {
	case OffModeNormal:
		v.release(pos, 0)
	case OffModeTime:
		off := math.Max(r.OffTime, wtMinRelease)
		keyed := v.keyed
		v.release(pos, off)
		if keyed {
			v.relTime = off
		}
	default:
		v.release(pos, wtCutSeconds)
	}
}

// controllerSource is implemented by engines that know the controller
// values of their presets.
type controllerSource interface {
	// presetControllers are the controller values the channel's preset sets
	// when it is selected.
	presetControllers(channel uint8) []ControllerValue
}

func (e *wtEngine) presetControllers(channel uint8) []ControllerValue {
	if pi := e.presets[channel&15]; pi >= 0 {
		return e.wt.Presets[pi].Controllers
	}
	return nil
}

func (e *overlayEngine) presetControllers(channel uint8) []ControllerValue {
	if e.useTop[channel&15] {
		return e.top.presetControllers(channel)
	}
	if s, ok := e.base.(controllerSource); ok {
		return s.presetControllers(channel)
	}
	return nil
}

// sostenutoSource is implemented by engines whose bank picks what the
// sostenuto pedal holds; see [Wavetable.SostenutoHoldsSustained].
type sostenutoSource interface {
	sostenutoHoldsSustained(channel uint8) bool
}

func (e *wtEngine) sostenutoHoldsSustained(uint8) bool { return e.wt.SostenutoHoldsSustained }

func (e *overlayEngine) sostenutoHoldsSustained(channel uint8) bool {
	if e.useTop[channel&15] {
		return e.top.sostenutoHoldsSustained(channel)
	}
	s, ok := e.base.(sostenutoSource)
	return ok && s.sostenutoHoldsSustained(channel)
}

// applyPreset sets the controllers of the channel's preset, as the SFZ
// set_ccN does when an instrument loads. It runs after a program change and
// at power on and reset, so the values replace what the channel held, as a
// program change of a new instrument starts from its own controller state.
// Reset All Controllers (CC 121) restores the ones it resets, so the
// instrument's start value (rather than 0) is what returns for modulation,
// expression and the pedals; volume, pan and the other controllers it
// leaves alone stay as the player set them.
func (c *channelState) applyPreset(e engine, ch uint8, only func(cc uint8) bool) {
	s, ok := e.(controllerSource)
	if !ok {
		return
	}
	for _, cv := range s.presetControllers(ch) {
		if cv.Controller >= ccAllSoundOff || (only != nil && !only(cv.Controller)) {
			continue
		}
		c.control(e, ch, cv.Controller, uint8(math.Round(math.Min(math.Max(cv.Value, 0), 1)*127)))
	}
}

// resetsController reports whether Reset All Controllers changes cc.
func resetsController(cc uint8) bool {
	return cc == ccModulation || cc == ccExpression || (cc >= ccSustain && cc <= 67)
}

// initPresets applies the controllers of the initial presets, after a
// power on or a reset of the channel state.
func (b *channelBank) initPresets(e engine) {
	for i := range b {
		b[i].applyPreset(e, uint8(i), nil)
	}
}
