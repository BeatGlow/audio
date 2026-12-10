// Package it plays Impulse Tracker modules.
//
// The format is [Impulse Tracker ITTECH]. [Load] and [Parse] read a module
// of at most 256 MiB into a [Module]. [NewReplay] builds a [Replay] with its
// [sequencer.ReplayConfig], which [sequencer.NewReplayPlayer] renders.
//
// # Registration
//
// [Sequencer] is built with [sequencer.New] and handles the ".it" extension.
// The package registers it with [media.RegisterSequencer] when it is
// imported. The media/sequencer/all bundle imports it for that side effect.
// The registered sequencer calls [NewReplay] without options and renders
// stereo signed 16-bit PCM at 48 kHz unless [media.WithRateHz] asks for
// another rate. [Module.Metadata] reports the module title.
//
// # Profiles
//
// [ProfileName] names the supported profile: PCM sample and instrument
// modes. Without options the replay uses its own clock and linear
// interpolation, and plays both planes of a stereo sample.
// [WithImpulseTrackerWAV] uses the clock and PCM mixer of the original WAV
// driver instead. That mixer reads only the first plane of a stereo sample.
// [WithStopAfterLoop] ends the pass when a position jump goes back to a row
// already played, and [Replay.StoppedAtRestart] reports that. Without it the
// replay keeps the module's restart.
//
// # Support
//
// The parser reads the old and new instrument headers, note maps and
// envelopes, sample sustain and normal loops, and IT 2.14 and IT 2.15
// sample compression. A sample with conversion flags other than signed,
// big-endian and delta fails to load. Embedded MIDI macros can change the
// filter parameters. The package does not drive external MIDI devices.
//
// [Impulse Tracker ITTECH]: https://github.com/jthlim/impulse-tracker/blob/58c44e48dfdf479b186db17df0f2fa494b8c9aa9/ReleaseDocumentation/ITTECH.TXT
package it
