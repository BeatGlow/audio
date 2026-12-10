package synth

import (
	"github.com/BeatGlow/audio"
)

// Instrument defines a reusable sound. Each new voice has independent playback state.
type Instrument[T audio.Sample] interface {
	NewVoice(format audio.Format) (Voice[T], error)
}

// Voice renders PCM and accepts controls on its own output-frame timeline.
// Callers serialize reads, scheduling, and activity checks.
type Voice[T audio.Sample] interface {
	audio.Source[T]

	// Schedule validates and queues an event. Events at the same frame run in
	// scheduling order, before that frame is rendered.
	Schedule(event VoiceEvent) error

	// Active reports whether a note is playing or finishing its tail.
	// A queued future trigger does not make an idle voice active.
	Active() bool
}

// VoiceEvent applies a control at a zero-based output frame.
type VoiceEvent struct {
	Frame   int64
	Control Control
}

// Control is a synth-owned command. Pass the concrete commands by value.
type Control interface {
	voiceControl()
}

// PitchKind identifies the units of a pitch value.
type PitchKind uint8

const (
	PitchHz         PitchKind = iota + 1 // Frequency in Hertz.
	PitchSampleStep                      // Source frames per output frame.
)

// Pitch is a frequency in Hertz or a step in source frames per output frame.
type Pitch struct {
	Kind  PitchKind
	Value float64
}

// Trigger starts a note at the given pitch, gain, and zero-based source offset.
type Trigger struct {
	Pitch             Pitch
	Gain              float64 // linear, 0 to 1.
	OffsetSourceFrame int64   // source frames.
}

// PCMFirstPass sets the exclusive source end of a PCM trigger's first pass.
// Schedule it immediately after Trigger at the same frame. A configured loop
// takes over at that boundary.
type PCMFirstPass struct{ EndSourceFrame int64 }

// Retrigger restarts a sound while preserving its pitch and gain.
type Retrigger struct {
	OffsetSourceFrame int64 // source frames.
	ResetEnvelope     bool
}

// SetPitch changes the pitch without resetting the phase or sample cursor.
// A zero sample step holds the cursor of a PCM voice.
type SetPitch struct{ Pitch Pitch }

// SetGain sets the voice's linear gain independently of its envelope.
type SetGain struct{ Gain float64 }

// SetPan places the voice between -1 (left) and +1 (right), with zero centered.
type SetPan struct{ Pan float64 }

// Release releases the current note.
type Release struct{}

// Cut stops the current note immediately.
type Cut struct{}

// Fade fades out the current note over a positive number of output frames.
type Fade struct{ Frames int64 }

// PCMFilter sets the Impulse Tracker resonant low-pass filter on a PCM voice.
// The cutoff is 110 * 2^(0.25 + Cutoff*Envelope/6144) Hz. The filter is off
// at Cutoff 127, Envelope 255 and Resonance 0.
type PCMFilter struct {
	Cutoff    uint8 // 0 to 127.
	Resonance uint8 // 0 to 127; each step lowers the damping by 0.1875 dB.
	Envelope  uint8 // filter envelope level, 0 to 255; scales Cutoff.
}

// PCMSurround reverses the phase of the right channel of a PCM voice.
type PCMSurround struct {
	Enabled bool
}

// PCMTrackerCut ramps the tail of an Impulse Tracker PCM voice for the
// remainder of the current sequencer tick.
type PCMTrackerCut struct{}

// PCMTrackerResetMix resets the WAV voice's gain ramp and filter history
// while preserving the clip and its current playback position.
type PCMTrackerResetMix struct{}

func (PCMTrackerCut) voiceControl() {}

func (PCMTrackerResetMix) voiceControl() {}

func (PCMFilter) voiceControl()   {}
func (PCMSurround) voiceControl() {}

func (PCMFirstPass) voiceControl() {}
func (Trigger) voiceControl()      {}
func (Retrigger) voiceControl()    {}
func (SetPitch) voiceControl()     {}
func (SetGain) voiceControl()      {}
func (SetPan) voiceControl()       {}
func (Release) voiceControl()      {}
func (Cut) voiceControl()          {}
func (Fade) voiceControl()         {}

// TriggerAt constructs a timed Trigger.
func TriggerAt(frame int64, pitch Pitch, gain float64, offsetSourceFrame int64) VoiceEvent {
	return VoiceEvent{
		Frame: frame,
		Control: Trigger{
			Pitch:             pitch,
			Gain:              gain,
			OffsetSourceFrame: offsetSourceFrame,
		},
	}
}

// RetriggerAt constructs a timed Retrigger.
func RetriggerAt(frame int64, offsetSourceFrame int64, resetEnvelope bool) VoiceEvent {
	return VoiceEvent{
		Frame: frame,
		Control: Retrigger{
			OffsetSourceFrame: offsetSourceFrame,
			ResetEnvelope:     resetEnvelope,
		},
	}
}

// SetPitchAt constructs a timed SetPitch.
func SetPitchAt(frame int64, pitch Pitch) VoiceEvent {
	return VoiceEvent{
		Frame:   frame,
		Control: SetPitch{Pitch: pitch},
	}
}

// SetGainAt constructs a timed SetGain.
func SetGainAt(frame int64, gain float64) VoiceEvent {
	return VoiceEvent{
		Frame:   frame,
		Control: SetGain{Gain: gain},
	}
}

// SetPanAt constructs a timed SetPan.
func SetPanAt(frame int64, pan float64) VoiceEvent {
	return VoiceEvent{
		Frame:   frame,
		Control: SetPan{Pan: pan},
	}
}

// ReleaseAt constructs a timed Release.
func ReleaseAt(frame int64) VoiceEvent {
	return VoiceEvent{
		Frame:   frame,
		Control: Release{},
	}
}

// CutAt constructs a timed Cut.
func CutAt(frame int64) VoiceEvent {
	return VoiceEvent{
		Frame:   frame,
		Control: Cut{},
	}
}

// FadeAt constructs a timed Fade.
func FadeAt(frame, frames int64) VoiceEvent {
	return VoiceEvent{
		Frame:   frame,
		Control: Fade{Frames: frames},
	}
}
