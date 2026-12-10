// Package synth renders MIDI with wavetable banks or OPL FM, scheduled or live.
//
// [Renderer] plays MIDI 1.0 channel messages with a [Bank]: [DefaultBank], the
// built-in General MIDI bank on an emulated YM3812, or a [Wavetable] that
// [LoadBank] reads from an SF2, SF3, DLS, SFZ or GUS file. Import synth/all
// to register every bank format. [Overlay] layers one bank over another.
// [Live] feeds a Renderer from realtime input, such as a MIDI keyboard.
//
// The package also has voice instruments: [Sine], [FM], [PCMInstrument] and
// [OPL], which drives a chip of package synth/opl with register writes.
// [Score] mixes [Track] notes on such voices, and [Tone] is a sine source.
//
// # Time bases
//
// [Renderer.Schedule] and [Renderer.ScheduleSysEx] take a zero-based output frame.
// [Live] takes the [time.Time] at which each message arrived, on the clock
// of [Live.Now], and maps it to the output frame one latency target later. A
// [Voice] takes [VoiceEvent] values on its own output-frame timeline, and a
// [Note] lasts a [time.Duration].
//
// # Envelopes
//
// Each engine has its own envelope type:
//   - [ADSR] is an [Envelope] of the voice instruments. Attack, Decay and
//     Release are [time.Duration] values, rounded down to whole frames;
//     Sustain is a linear level from 0 to 1.
//   - [DAHDSR] is the envelope of the wavetable engine, in
//     [Region.VolumeEnvelope] and [Region.ModulationEnvelope]. Delay,
//     Attack, Hold, Decay and Release are in seconds. Sustain is in dB of
//     attenuation in the volume envelope and a fraction of full scale, 0 to
//     1, in the modulation envelope.
//   - [PointEnvelope] is the tracker [Envelope] of voices that implement
//     [TickVoice], such as those of [FM] and [PCMInstrument]. Point and loop
//     positions are in envelope ticks, the intervals the caller passes to
//     [TickVoice.ScheduleTick]. The value is a linear gain from 0 to 1 for
//     volume, a pan offset from -1 to 1, or semitones for pitch.
package synth
