// Package stm plays Scream Tracker 2 modules.
//
// [Load] and [Parse] read a file of at most 256 MiB with format version
// 2.00, 2.10, 2.20 or 2.21 into a [Module]: four channels, 64-row patterns,
// up to 128 orders (64 in version 2.00) and 31 signed 8-bit mono samples.
// An order of 98, 99 or 255 ends the song. An order that names an undeclared
// pattern directly before the end is dropped. Parse rejects other versions,
// invalid note bytes, other orders that name missing patterns, and sample
// data that overlaps the header or patterns.
//
// # Replay
//
// [NewReplay] builds a [Replay] for the shared sequencer player. It mixes
// the four voices into one mono signal, as the original unsigned 8-bit DAC
// accumulator does ([ProfileName]). Stereo output repeats the mono signal on
// both channels. Output with more than two channels is rejected.
//
// [WithDriver] selects the playback revision: [ST22], the default, [ST224]
// with its arpeggio and sample tuning, or [ST23] with its own clock, mixer
// and combined effects. Later trackers share the 2.21 version marker, so the
// file cannot say which driver it needs and the caller chooses. The replay
// arithmetic is adapted from st2play. See LICENSE.st2play.
//
// # Registration
//
// [Sequencer] is built with [sequencer.New] for the ".stm" extension and is
// registered with [media.RegisterSequencer] when the package is imported.
// The media/sequencer/all bundle imports it for that purpose. The registered
// sequencer uses the [ST22] driver, renders one pass as stereo signed 16-bit
// PCM at 48 kHz unless another rate is requested, and reports the module
// title as metadata. Use [NewReplay] with [WithDriver] for the later drivers.
package stm
