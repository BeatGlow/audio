// Package midi plays Standard MIDI and RMI files through a synth bank.
//
// [Load] reads a Standard MIDI File or an RMI file, and the registered
// sequencer plays it through [github.com/BeatGlow/audio/media]. The events
// are scheduled as [github.com/BeatGlow/audio/synth/midi] describes and
// rendered by [github.com/BeatGlow/audio/synth] with [synth.DefaultBank],
// the bank of [WithBank], or the DLS collection embedded in an RMI file over
// either.
//
// Each rule below carries its source: S for the specification, C for a
// choice of the maintainers where the specification is silent.
//
// The render keeps the synth's resolution to the output (C, maintainers'
// choice (#246)): a float replay holds the mix unrounded and unclipped, and
// an integer replay rounds it once to the full width of its sample type,
// exact ties half away from zero (C, maintainers' choice (#246)).
//
// A song ends after its last event once every voice has finished, after the
// tail of [WithTail], 10 seconds by default, or once the output from the
// last event on has stayed below one least significant bit of the output
// encoding for 100 ms, whichever comes first (C, maintainers' choice (#246),
// with the bit of the output encoding from #251). The 100 ms of quiet stay
// in the output.
package midi
