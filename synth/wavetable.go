package synth

// Wavetable is a sample-based instrument bank. The loader packages, such as
// synth/sf2, fill it from bank files; a *Wavetable is a [Bank]. Values are
// in physical units so that every bank format maps onto the same voice.
//
// A Wavetable must not change after it is passed to [NewRenderer].
type Wavetable struct {
	Name    string
	Presets []Preset
	Samples []SampleData
	// Gain is the linear gain of the mix of this bank, so that each format
	// can match the absolute level of its reference player. 0 selects the
	// default of the engine, 0.32 (-9.9 dB).
	Gain float64
	// SostenutoHoldsSustained makes the sostenuto pedal (CC 66) also hold
	// the notes that the sustain pedal holds when it goes down, after their
	// keys went up, as sforzando does for SFZ. Otherwise sostenuto holds
	// only the keys that are down then.
	SostenutoHoldsSustained bool
}

// Preset is one playable instrument, selected by bank and program.
type Preset struct {
	Name string
	// Controllers are controller values the engine sets on a channel when
	// it selects the preset, as the SFZ set_ccN.
	Controllers []ControllerValue
	// Bank is the SoundFont bank number: 0 to 127 for melodic presets,
	// reached by bank select CC 0 (the MSB; the LSB is ignored), and
	// DrumBank for percussion kits. A preset at a larger number is reached
	// by exactly MSB*128+LSB with a non-zero MSB and LSB.
	Bank    uint16
	Program uint8
	// Regions are the sample zones of the preset. A note starts a voice for
	// every region whose key and velocity ranges contain it.
	Regions []Region
}

// DrumBank is the [Preset.Bank] of percussion kits, as in SoundFont 2. MIDI
// channel 10 plays from it.
const DrumBank uint16 = 128

// RegionLoop is how a region loops its sample.
type RegionLoop uint8

const (
	// RegionLoopNone plays the sample once.
	RegionLoopNone RegionLoop = iota
	// RegionLoopContinuous repeats the loop until the voice ends.
	RegionLoopContinuous
	// RegionLoopSustain repeats the loop until note off, then plays to the end.
	RegionLoopSustain
)

// Region is one sample zone with its generators already resolved: the
// loader combines instrument and preset levels, so the values are final.
type Region struct {
	KeyLo, KeyHi uint8 // inclusive key range.
	VelLo, VelHi uint8 // inclusive velocity range.

	Sample int // index into Wavetable.Samples.
	// Stereo makes the region play SampleRight together with Sample, as the
	// left and right channel of a stereo sample, each as a mono voice. One
	// note on starts both from the same random draws, delay, start offset,
	// release and modulation, and each has its own filter and equalizer
	// state. Width mixes the channels linearly: the left output gets
	// (1+Width)/2 of the left channel and (1-Width)/2 of the right one, the
	// right output the reverse, so 1 plays the channels apart, 0 plays the
	// mono mix in both and a negative value swaps them; values beyond 1
	// widen further. Pan is a balance: it scales the two outputs by the pan
	// gains of a mono voice. Without Stereo, or when SampleRight is not a
	// sample with data, the region plays Sample alone and Width has no
	// effect. A pair counts as two voices against the polyphony limit and is
	// stolen together.
	Stereo      bool
	SampleRight int // index into Wavetable.Samples, used with Stereo.
	Width       float64

	// RootKey is the key at which the sample plays at its recorded pitch.
	RootKey uint8
	// Tune is the pitch offset in cents, including the sample correction.
	Tune float64
	// ScaleTuning is the pitch change per key in cents, normally 100.
	ScaleTuning float64
	// FixedKey and FixedVelocity override the played key and velocity when
	// not negative.
	FixedKey, FixedVelocity int

	Loop               RegionLoop
	LoopStart, LoopEnd int // sample frames, end exclusive.
	// OneShot makes the voice ignore the note off and the sustain pedal of
	// its key and play to the end of the sample, as SFZ loop_mode=one_shot.
	// A cut (exclusive class, all sound off, voice stealing) still ends it.
	OneShot    bool
	Start, End int // playback range in sample frames, end exclusive.

	// Attenuation is in dB, at least 0 unless Boost is set.
	Attenuation float64
	// Boost lets Attenuation and its sum with the modulators go below 0
	// dB, down to -144: a gain, as SFZ volume up to +6 dB and amp_keytrack
	// below its centre. Without it the sum stays within 0 to 144 dB, the
	// range of SoundFont 2.04 initialAttenuation.
	Boost bool
	// Pan is -1 hard left, 0 center, 1 hard right.
	Pan float64

	VolumeEnvelope DAHDSR // Sustain in dB of attenuation.
	// VolumeCurve is the shape of the decay and release of VolumeEnvelope.
	VolumeCurve        VolumeCurve
	ModulationEnvelope DAHDSR // Sustain as a fraction of full scale, 0 to 1.
	// ModulationCurve is the shape of the decay and release of
	// ModulationEnvelope: VolumeCurveDB is linear, Decay and Release the
	// times for the full range from 1 to 0; VolumeCurveARIA is the
	// exponential of the ARIA volume envelope, applied to the level.
	ModulationCurve VolumeCurve
	// ConvexModAttack makes the attack of ModulationEnvelope follow the
	// convex curve of SoundFont 2.04 section 8.2.1 (the concave curve of
	// 8.4.1, 1 + (40/96) log10(x), with its ends reversed) instead of a
	// line, as generator 26 (attackModEnv) asks: "Note that the attack is
	// convex".
	ConvexModAttack bool
	ModulationLFO   LFO
	VibratoLFO      LFO

	// FilterCutoff is the lowpass cutoff in Hz; 0 or 20000 and above means
	// an open filter, which runs only when ModEnvToFilter or ModLFOToFilter
	// sweeps it from about 20 kHz. FilterQ is the resonance in dB.
	FilterCutoff, FilterQ float64
	// FilterType is the response of the filter above; the zero value is
	// the two pole lowpass.
	FilterType FilterType
	// FilterStages is how many copies of the filter above run in series,
	// as the SFZ lpf_4p (2) and lpf_6p (3); 0 and 1 run one.
	FilterStages uint8
	// FilterResonance is how FilterQ and Filter2.Q set the resonance of
	// the two pole filters.
	FilterResonance FilterResonance
	// Filter2 is a second filter after the first, as the SFZ fil2. It is
	// off while its Cutoff is 0.
	Filter2 RegionFilter
	// EQ is a chain of peaking equalizer bands after the filters, as the
	// SFZ eqN. A band with Gain 0 and no modulator passes the signal.
	EQ []RegionEQ

	ModEnvToPitch  float64 // cents at full modulation envelope.
	ModEnvToFilter float64 // cents of cutoff at full modulation envelope.
	ModLFOToPitch  float64 // cents at full LFO swing.
	ModLFOToFilter float64 // cents of cutoff at full LFO swing.
	ModLFOToVolume float64 // dB at full LFO swing.
	VibLFOToPitch  float64 // cents at full LFO swing.

	// KeyToVolHold and the others scale envelope hold and decay times per
	// key away from 60, in timecents per key.
	KeyToVolHold, KeyToVolDecay float64
	KeyToModHold, KeyToModDecay float64

	// ExclusiveClass, when not zero, cuts other voices of the same class on
	// the same channel at note on, as for open and closed hi-hats.
	ExclusiveClass int
	// OffMode is how a voice ends when another voice cuts it through
	// ExclusiveClass. OffTime is the fade for OffModeTime, in seconds.
	OffMode OffMode
	OffTime float64
	// ReverbSend and ChorusSend are the region's send levels to the reverb
	// and chorus effects, 0 to 1. The wavetable engine adds the channel
	// controllers CC 91 (reverb) and CC 93 (chorus) at 0.2 of full scale
	// for a value of 127, as the SoundFont 2.04 default modulators do, and
	// clamps the sum to 0 to 1.
	ReverbSend, ChorusSend float64

	// Modulators add to the fields above while the voice plays, on top of
	// the engine's default modulation (velocity, volume and expression,
	// pan, pitch bend, the modulation wheel and the effect sends).
	//
	// Each modulator adds Amount times its mapped inputs (SoundFont 2.04
	// section 8.2.1: 7 bit sources over 128 for linear and switch curves
	// and over 127 for concave and convex, the wheel over 16384) to its
	// ModDest, in the units of the matching field. Realtime destinations
	// follow the controllers at the control rate; envelope, sustain and
	// sample start destinations are read once at note on. Totals are
	// clamped to the valid range of the field: attenuation 0 to 144 dB,
	// FilterQ 0 to 96 dB, pan -1 to 1, sustains to their range.
	Modulators []Modulator
	// NoDefaultVelocity turns off the engine's velocity to attenuation
	// curve, for a region whose Modulators carry its own.
	NoDefaultVelocity bool
	// NoDefaultVelocityFilter turns off the engine's velocity to filter
	// cutoff, -2400 cents at velocity 0 (SoundFont 2.04 section 8.4.2), for
	// banks whose format has no such default or carries its own.
	NoDefaultVelocityFilter bool
	// NoDefaultExpression turns off the engine's expression (CC 11) curve,
	// for banks whose format does not apply one by default.
	NoDefaultExpression bool
	// NoDefaultModWheel turns off the engine's CC 1 vibrato, 50 cents at
	// 127 (SoundFont 2.04 section 8.4.3), for banks whose format does not
	// apply one by default.
	NoDefaultModWheel bool
	// FullScaleInputs makes the linear unipolar 7 bit inputs of Modulators
	// (velocity, key, pressure and controllers without Curve or Table) read
	// i/127, so that 127 is 1, as SFZ scales them; otherwise they read
	// i/128, as SoundFont 2.04 section 8.2.1.
	FullScaleInputs bool
	// Selection holds the conditions beyond key and velocity for the region
	// to play.
	Selection Selection
	// DynamicVolumeEnvelope makes the Modulators of the attack, hold, decay
	// and release times (ModDestVolAttack, ModDestVolHold, ModDestVolDecay,
	// ModDestVolRelease) that read a controller follow it while the note
	// plays, as sforzando evaluates the SFZ ampeg_*_onccN: the release time
	// until note off, and the other times until their stage starts. The
	// sustain level keeps its note on value.
	DynamicVolumeEnvelope bool
	// DynamicVolumeRunning makes the controllers also change a stage under
	// way, as the SFZ ampeg_dynamic in sforzando: a controller Modulator of
	// ModDestVolDelay follows during the delay, an attack or hold under way
	// keeps the fraction it has done and plays the rest at the new time, and
	// a decay or release under way continues from its current level at the
	// new rate. It needs DynamicVolumeEnvelope and VolumeCurveARIA for the
	// decay.
	DynamicVolumeRunning bool

	// Delay is the time from note on to the start of the voice, in seconds.
	// A note off during the delay does not cancel the note, as in ARIA: it
	// starts and releases at once.
	Delay float64
	// The random ranges are drawn once per note on, uniformly from
	// [Lo, Hi], and added: PitchRandom in cents to the pitch, GainRandom
	// in dB to the gain (positive is louder), DelayRandom in seconds to
	// Delay and StartRandom in frames to Start. A zero range adds nothing.
	PitchRandom, GainRandom, DelayRandom, StartRandom RandomRange

	// LFOs and Envelopes are extra generators that modulators read with
	// ModSourceLFO and ModSourceEnvelope and ModInput.Index, as the SFZ
	// ARIA lfoN and egN.
	LFOs      []RegionLFO
	Envelopes []RegionEnvelope
}

// FilterType is the response of a region filter.
type FilterType uint8

const (
	FilterLowpass   FilterType = iota // two pole lowpass, FilterQ is the resonance peak.
	FilterHighpass                    // two pole highpass.
	FilterBandpass                    // two pole bandpass.
	FilterNotch                       // two pole band reject.
	FilterLowpass1                    // one pole lowpass, without resonance.
	FilterHighpass1                   // one pole highpass, without resonance.
)

// FilterResonance is how a resonance in dB sets a two pole filter, whose
// quality factor q is the gain at the cutoff relative to the passband.
type FilterResonance uint8

const (
	// FilterResonanceSF2 follows SoundFont 2.04 8.1.2, generator 9
	// (initialFilterQ), tag S: the resonance R dB is the height above the
	// DC gain at the cutoff, q = 10^(R/20), and "the gain at DC is reduced
	// by half the specified gain". R of 0 or less "indicates the filter is
	// not resonant" and plays as a Butterworth (q = 1/sqrt 2), -3 dB at the
	// cutoff, as FluidSynth and SpessaSynth measure (unspecified, kept).
	FilterResonanceSF2 FilterResonance = iota
	// FilterResonanceSFZ is the SFZ resonance: q = 10^(R/20) without a DC
	// change, so the gain at the cutoff is R dB (tag C: matches the
	// sforzando render; sforzando 1.982 renders lpf_2p, hpf_2p, bpf_2p and
	// brf_2p at resonance 3 to 24 within 0.12 dB of it).
	FilterResonanceSFZ
)

// RegionFilter is a filter with a cutoff in Hz and a resonance Q in dB.
type RegionFilter struct {
	Type   FilterType
	Cutoff float64
	Q      float64
	// Stages is how many copies of the filter run in series, as
	// Region.FilterStages.
	Stages uint8
}

// RegionEQ is a peaking equalizer band: Gain dB at Frequency Hz over
// Bandwidth octaves.
type RegionEQ struct {
	Frequency, Bandwidth, Gain float64
}

// OffMode is how a voice cut by an exclusive class ends.
type OffMode uint8

const (
	OffModeFast   OffMode = iota // the engine's short cut fade.
	OffModeNormal                // the release of the volume envelope.
	OffModeTime                  // a fade over Region.OffTime.
)

// ControllerValue is a controller number with a value from 0 to 1.
type ControllerValue struct {
	Controller uint8
	Value      float64
}

// RandomRange is a range for a value drawn at note on.
type RandomRange struct{ Lo, Hi float64 }

// LFOWave is the waveform of a [RegionLFO], numbered as the SFZ ARIA
// lfoN_wave.
type LFOWave uint8

const (
	LFOTriangle LFOWave = iota // 0 at phase 0, 1 at 0.25, -1 at 0.75.
	LFOSine                    // sin(2 pi phase).
	LFOPulse75                 // 1 for the first 75 percent of the cycle, then 0.
	LFOSquare                  // 1 for the first half of the cycle, then 0.
	LFOPulse25                 // 1 for the first 25 percent of the cycle, then 0.
	LFOPulse12                 // 1 for the first 12.5 percent of the cycle, then 0.
	LFORampUp                  // -1 to 1 over the cycle.
	LFORampDown                // 1 to -1 over the cycle.
	// LFOSampleHold holds a random value from -1 to 1 and draws a new one
	// twice per cycle, at phase 0 and 0.5, as sfzformat.com specifies.
	LFOSampleHold LFOWave = 12
)

// RegionLFO is a low frequency oscillator from -1 to 1 (the pulse and
// square waves from 0 to 1, as in ARIA). It starts Delay
// seconds after note on at Phase (0 to 1 of a cycle), and its output
// grows linearly from 0 to full over Fade seconds after that.
type RegionLFO struct {
	Wave      LFOWave
	Frequency float64 // Hz.
	Delay     float64 // seconds.
	Fade      float64 // seconds.
	Phase     float64 // 0 to 1 of a cycle.
}

// RegionEnvelope is a multi-segment envelope. From note on it moves
// through Points: each point is reached Time seconds after the previous
// one (the first after note on, from level 0). While the key is held it
// stops at the point Sustain (an index; negative means no sustain point);
// at note off it continues from there to the last point.
//
// When Amplitude is set it replaces Region.VolumeEnvelope: the voice gain
// is its level (0 to 1, linear) and the voice ends when it has passed the
// last point after note off.
type RegionEnvelope struct {
	Points    []EnvelopeSegment
	Sustain   int
	Amplitude bool
}

// EnvelopeSegment is one point of a [RegionEnvelope]. Level is from -1 to
// 1. Shape bends the segment that ends at this point: 0 is linear, a
// positive value is slow then fast, a negative one fast then slow, as the
// SFZ ARIA egN_shapeX.
type EnvelopeSegment struct {
	Time, Level, Shape float64
}

// VolumeCurve is the shape of the decay and release of a volume envelope.
type VolumeCurve uint8

const (
	// VolumeCurveDB decays and releases linearly in dB (SoundFont 2.04
	// 8.1.2, generators 36 and 38): Decay and Release are the times for
	// 100 dB, so a decay to a sustain of S dB takes Decay*S/100 seconds.
	VolumeCurveDB VolumeCurve = iota
	// VolumeCurveARIA follows Plogue sforzando 1.982 (ARIA engine), the
	// SFZ authority: the decay approaches the sustain amplitude s
	// exponentially, s + (1-s)*exp(-k*t/((1-s)*Decay)), and the release
	// falls linearly in dB, k nepers (90.3 dB, 2^-15) per Release seconds,
	// with k = 15 ln 2. Decay and Release are the SFZ times.
	VolumeCurveARIA
)

// DAHDSR is a delay, attack, hold, decay, sustain and release envelope. Times
// are in seconds.
type DAHDSR struct {
	Delay, Attack, Hold, Decay, Release float64
	Sustain                             float64
}

// LFO is a low-frequency oscillator from -1 to 1, a triangle unless Wave
// says otherwise. It starts at phase 0 after Delay, and its output grows
// linearly from 0 to full over Fade seconds after that.
type LFO struct {
	Delay     float64 // seconds before the LFO starts.
	Frequency float64 // Hz.
	Wave      LFOWave // LFOTriangle or LFOSine.
	Fade      float64 // seconds.
}

// SampleData is mono PCM audio normalized to -1..1.
type SampleData struct {
	Name   string
	Data   []float32
	RateHz int
}
