// Package xm plays FastTracker 2 Extended Module files.
//
// The format is [FastTracker 2 XM]. [Parse] reads version 1.04 files with
// 1 to 32 channels and up to 128 instruments, and rejects other versions
// and files over 256 MiB. Samples are mono 8- or 16-bit delta PCM. Stereo
// samples and ModPlug ADPCM samples are rejected.
//
// The replay covers linear and Amiga periods, note-to-sample keymaps,
// sample finetune and relative notes, forward and bidirectional loops,
// volume and pan envelopes with sustain, loop, key-off and fadeout, and
// automatic vibrato. It runs the FastTracker 2 effects and volume-column
// commands. Effect letters that FastTracker 2 ignores are no-ops, and any
// other command fails the replay. OpenMPT extensions are not supported.
//
// [NewReplay] takes [Option] values. [WithAdditionalPlays] plays the song
// again from its restart order, and [WithFastTrackerWAV] uses the
// FastTracker 2 WAV renderer's tick lengths and fixed-point pitch, up to
// 48 kHz.
//
// [Sequencer] is built with sequencer.New and registered with the media
// package from this package's init function. The media/sequencer/all
// bundle imports this package for that side effect. The registered
// sequencer reads ".xm" files and replays them as [NewReplay] does without
// options: one pass on the usual tracker clock. It renders stereo signed
// 16-bit PCM at 48 kHz unless the caller sets another rate, and reports the
// module title as metadata. Call [NewReplay] directly for the other
// settings.
//
// [FastTracker 2 XM]: https://github.com/milkytracker/MilkyTracker/blob/c955afd0be5dd723f92483e78ca5e272c80ec380/resources/reference/xm-form.txt
package xm
