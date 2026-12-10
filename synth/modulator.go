package synth

// ModSource is the input of a [Modulator].
type ModSource uint8

const (
	// ModSourceNone is the constant 1 (SoundFont 2.04 8.2.1: "treated as
	// if its value were set to '1'. It should not be a means to turn off a
	// modulator"). A modulator with ModSourceNone for both inputs is a
	// constant, which the loaders fold into the region, and the engine
	// ignores it.
	ModSourceNone ModSource = iota
	// ModSourceVelocity is the note on velocity, 0 to 127.
	ModSourceVelocity
	// ModSourceKey is the played key number, 0 to 127.
	ModSourceKey
	// ModSourcePolyPressure is the polyphonic key pressure of the note.
	ModSourcePolyPressure
	// ModSourceChannelPressure is the channel pressure.
	ModSourceChannelPressure
	// ModSourcePitchWheel is the pitch wheel, 0 to 16383 with 8192 centered.
	ModSourcePitchWheel
	// ModSourcePitchWheelSensitivity is the RPN 0 bend range in semitones
	// over 127.
	ModSourcePitchWheelSensitivity
	// ModSourceCC is the controller [ModInput.CC], 0 to 127.
	ModSourceCC

	// The sources below change while the note plays and are read at every
	// control tick (64 frames). At note on they are 0, so a note on
	// destination sees 0.

	// ModSourceVolEnv is the volume envelope as a level from 0 to 1: it
	// rises linearly during the attack, then follows the attenuation over
	// 96 dB, reversed (1 is full level). This is the DLS EG1 output.
	ModSourceVolEnv
	// ModSourceModEnv is the modulation envelope, 0 to 1 (DLS EG2).
	ModSourceModEnv
	// ModSourceModLFO is the modulation LFO, -1 to 1. An LFO source is
	// already bipolar: Bipolar has no effect, Negative inverts it, and a
	// curve applies to the distance from 0, mirrored below it.
	ModSourceModLFO
	// ModSourceVibLFO is the vibrato LFO, -1 to 1, as ModSourceModLFO.
	ModSourceVibLFO
	// ModSourceLFO is Region.LFOs[ModInput.Index], -1 to 1, as
	// ModSourceModLFO. An index past the end reads 0.
	ModSourceLFO
	// ModSourceEnvelope is Region.Envelopes[ModInput.Index], -1 to 1, as
	// ModSourceModLFO. An index past the end reads 0.
	ModSourceEnvelope

	// The sources below are constants of the note, fixed at note on and
	// the same for the note on destinations and the ones read every
	// control tick (see [ModSource.NoteConstant]).

	// ModSourceRandom is a random number from 0 to 1, drawn once per note
	// on for each voice from the engine's seeded generator.
	ModSourceRandom
	// ModSourceRandomBipolar is a random number from -1 to 1 as
	// ModSourceRandom, drawn independently of it. An already bipolar
	// source: Bipolar has no effect, Negative inverts it.
	ModSourceRandomBipolar
	// ModSourceAlternate is 0 for the first note on of a channel, then 1,
	// 0, 1 and so on: it flips at every note on of the channel, whichever
	// regions the note starts.
	ModSourceAlternate
	// ModSourceKeyDelta is the distance in semitones from the key of the
	// previous note on of the channel to this one, signed (up is
	// positive), 0 for the first note. It is not normalized, so Table and
	// Curve do not apply; Negative inverts it. Switch keys of region
	// selection do not count as previous notes.
	ModSourceKeyDelta
	// ModSourceKeyDeltaAbs is the absolute value of ModSourceKeyDelta.
	ModSourceKeyDeltaAbs
)

// NoteConstant reports whether the source is fixed at note on and never
// changes while the note plays.
func (s ModSource) NoteConstant() bool {
	switch s {
	case ModSourceNone, ModSourceVelocity, ModSourceKey, ModSourceRandom,
		ModSourceRandomBipolar, ModSourceAlternate, ModSourceKeyDelta, ModSourceKeyDeltaAbs:
		return true
	}
	return false
}

// ModCurve shapes a normalized input as in SoundFont 2.04 section 8.2.1.
// A bipolar input is shaped by its magnitude and keeps its sign.
type ModCurve uint8

const (
	ModCurveLinear  ModCurve = iota // the input unchanged.
	ModCurveConcave                 // -(40/96) log10(1-x): slow, then fast.
	ModCurveConvex                  // 1 - concave(1-x): fast, then slow.
	ModCurveSwitch                  // the low end below half the range, the high end from there.
)

// ModInput maps a source to 0 to 1, or -1 to 1 when Bipolar. The raw value
// is normalized over its range, reversed when Negative, shaped by Curve or
// by Table, then made bipolar.
type ModInput struct {
	Source   ModSource
	CC       uint8 // the controller for ModSourceCC.
	Curve    ModCurve
	Bipolar  bool
	Negative bool
	// Table, when not empty, replaces Curve: 128 values indexed by the
	// 7 bit input (the pitch wheel uses its top 7 bits), each already the
	// unipolar output 0 to 1. Bipolar and Negative still apply.
	Table []float32
	// Index selects the generator for ModSourceLFO and ModSourceEnvelope.
	Index uint8
}

// ModDest is what a [Modulator] changes. The units are those of the
// matching [Region] field; the modulator adds Amount times its inputs.
type ModDest uint8

const (
	ModDestNone            ModDest = iota // no destination; the modulator does nothing.
	ModDestPitch                          // cents.
	ModDestFilterCutoff                   // cents.
	ModDestFilterQ                        // dB.
	ModDestAttenuation                    // dB, more is quieter.
	ModDestPan                            // -1 to 1.
	ModDestReverbSend                     // 0 to 1.
	ModDestChorusSend                     // 0 to 1.
	ModDestModLFOToPitch                  // cents.
	ModDestModLFOToFilter                 // cents.
	ModDestModLFOToVolume                 // dB.
	ModDestVibLFOToPitch                  // cents.
	ModDestModEnvToPitch                  // cents.
	ModDestModEnvToFilter                 // cents.
	ModDestModLFOFrequency                // cents of frequency.
	ModDestVibLFOFrequency                // cents of frequency.

	// The destinations below take effect at note on only, as SFZ and DLS
	// define them. Times are timecents (1200 per doubling); the sustain of
	// the volume envelope is dB of attenuation and of the modulation
	// envelope a fraction.
	ModDestVolDelay    // timecents.
	ModDestVolAttack   // timecents.
	ModDestVolHold     // timecents.
	ModDestVolDecay    // timecents.
	ModDestVolSustain  // dB of attenuation.
	ModDestVolRelease  // timecents.
	ModDestModDelay    // timecents.
	ModDestModAttack   // timecents.
	ModDestModHold     // timecents.
	ModDestModDecay    // timecents.
	ModDestModSustain  // fraction of full scale.
	ModDestModRelease  // timecents.
	ModDestSampleStart // frames added to Region.Start.

	// ModDestLFOFrequency adds Hz to the frequency of
	// Region.LFOs[Modulator.DestIndex], at every control tick.
	ModDestLFOFrequency

	// The destinations below take effect at note on only. They select a
	// generator with Modulator.DestIndex and, for the envelope ones, a
	// point with Modulator.DestPoint.
	ModDestDelay         // seconds added to Region.Delay.
	ModDestLFODelay      // seconds added to Region.LFOs[DestIndex].Delay.
	ModDestLFOFade       // seconds added to Region.LFOs[DestIndex].Fade.
	ModDestLFOPhase      // cycles added to Region.LFOs[DestIndex].Phase.
	ModDestEnvelopeTime  // seconds added to the Time of a point of Region.Envelopes[DestIndex].
	ModDestEnvelopeLevel // added to the Level of that point, clamped to -1 to 1.
	ModDestEnvelopeShape // added to the Shape of that point.

	// The destinations below follow the controllers at every control tick.
	ModDestEQFrequency   // Hz added to Region.EQ[DestIndex].Frequency.
	ModDestEQBandwidth   // octaves added to Region.EQ[DestIndex].Bandwidth.
	ModDestEQGain        // dB added to Region.EQ[DestIndex].Gain.
	ModDestFilter2Cutoff // cents of Region.Filter2.Cutoff.
	ModDestFilter2Q      // dB added to Region.Filter2.Q.
)

// Modulator adds Amount times the product of its two inputs to a
// destination, as SoundFont 2 modulators and DLS connections do. An input
// with ModSourceNone is 1.
type Modulator struct {
	Source, AmountSource ModInput
	Dest                 ModDest
	Amount               float64
	// DestIndex selects the LFO, envelope or EQ band of the destinations
	// that name one. DestPoint selects the point of the envelope.
	DestIndex, DestPoint uint8
}

// RegionTrigger is when a region starts a voice.
type RegionTrigger uint8

const (
	// TriggerAttack starts at note on.
	TriggerAttack RegionTrigger = iota
	// TriggerRelease starts at note off of a key held in the region's key
	// and velocity range, with the note on velocity.
	TriggerRelease
	// TriggerFirst starts at note on when no other key is held on the channel.
	TriggerFirst
	// TriggerLegato starts at note on when another key is held on the channel.
	TriggerLegato
	// TriggerReleaseKey is TriggerRelease at the key's own note off, even
	// while a sustain or sostenuto pedal holds the note.
	TriggerReleaseKey
)

// OptKey is an optional key number for [Selection]; the zero value is unset.
type OptKey struct {
	Key uint8
	Set bool
}

// CCRange gates a region on the value of one controller, as SFZ locc and
// hicc do: the region plays when Lo <= value <= Hi.
type CCRange struct {
	CC, Lo, Hi uint8
}

// Selection holds the conditions beyond key and velocity under which a
// region plays. The zero value always plays at note on.
//
// The conditions are evaluated per channel by the wavetable engine. A note
// on plays the region when its key and velocity match, the Trigger allows
// it, and every other condition holds, with the round robin counted last.
// Keys in a switch range count as held for SwitchDown and SwitchUp, but
// not for TriggerFirst and TriggerLegato, and are not the previous note for
// SwitchPrevious. SwitchLast without SwitchSet is ignored. State is cleared
// at program change and reset. A release trigger region starts at note off
// and evaluates the same conditions then; its voice ignores later note on
// and note off of the key, plays a looping region's release at once, and
// otherwise plays the sample to its end.
type Selection struct {
	Trigger RegionTrigger

	// SeqLength and SeqPosition make round robins: the region keeps a
	// counter of the notes that matched it, and plays on note n (from 0)
	// when n mod SeqLength equals SeqPosition-1. SeqLength 0 or 1 always plays.
	SeqLength, SeqPosition int

	// RandLo and RandHi select a region with a random number drawn once per
	// note on from [0, 1): it plays when RandLo <= r < RandHi. Both 0
	// means always.
	RandLo, RandHi float64

	// SwitchLo and SwitchHi, when SwitchSet, are the key switch range:
	// keys in it change the switch state of the channel and play no region
	// that has this range. SwitchLast plays the region only when the last
	// key pressed in the range was it; SwitchDefault is that key before any
	// is pressed.
	SwitchSet                 bool
	SwitchLo, SwitchHi        uint8
	SwitchLast, SwitchDefault OptKey
	// SwitchDown and SwitchUp play the region only while that key is held,
	// or not held.
	SwitchDown, SwitchUp OptKey
	// SwitchPrevious plays the region only when the previous note on of the
	// channel had this key.
	SwitchPrevious OptKey

	// CC gates the region on controller values; all ranges must hold.
	CC []CCRange

	// ReleaseDecay is the attenuation in dB per second since note on that
	// a release trigger voice starts with, as SFZ rt_decay.
	ReleaseDecay float64
}

// constant reports whether both inputs of m are ModSourceNone.
func (m *Modulator) constant() bool {
	return m.Source.Source == ModSourceNone && m.AmountSource.Source == ModSourceNone
}
