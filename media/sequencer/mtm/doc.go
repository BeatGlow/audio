// Package mtm plays MultiTracker modules.
//
// [Load] and [Parse] read a file of at most 256 MiB into a [Module]: up to
// 32 channels, 1 to 64 rows per pattern, up to 128 orders, patterns built
// from reusable 64-row tracks, and 8-bit or 16-bit unsigned samples. Parse
// rejects a file without the "MTM" signature, orders and patterns that name
// missing patterns or tracks, and truncated sample data.
//
// # Replay
//
// [NewReplay] builds a [Replay] for the shared sequencer player. [WithProfile]
// selects one of two profiles. [RenaissanceGUS] follows the original editor:
// separate row and effect timers and a 32-voice Gravis UltraSound mix. It
// plays only modules with 64 rows per pattern and a sample bank of at most
// 1 MiB, and renders mono or front stereo. [OpenMPT] mixes the samples in
// software and keeps both commands when a row sets speed and tempo. Without
// [WithProfile], NewReplay uses RenaissanceGUS for modules with 64 rows per
// pattern and OpenMPT otherwise. An explicit RenaissanceGUS returns
// [ErrRenaissanceRows] for other row counts.
//
// # Registration
//
// [Sequencer] is built with [sequencer.New] for the ".mtm" extension and is
// registered with [media.RegisterSequencer] when the package is imported.
// The media/sequencer/all bundle imports it for that purpose. The registered
// sequencer picks the profile as NewReplay does without options, renders one
// pass as stereo signed 16-bit PCM at 48 kHz unless another rate is
// requested, and reports the module title as metadata. Use [NewReplay] with
// [WithProfile] to choose a profile.
package mtm
