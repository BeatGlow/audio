// Package s3m plays Scream Tracker 3 modules.
//
// [Load] and [Parse] read a module of at most 256 MiB into a [Module].
// [NewReplay] builds a [Replay] with its [sequencer.ReplayConfig], which
// [sequencer.NewReplayPlayer] renders. AdLib instruments play on a YM3812
// (OPL2). The reference for that part is the Yamaha YM3812 data sheet.
//
// # Registration
//
// [Sequencer] is built with [sequencer.New] and handles the ".s3m" extension.
// The package registers it with [media.RegisterSequencer] when it is
// imported. The media/sequencer/all bundle imports it for that side effect.
// The registered sequencer calls [NewReplay] without options and renders
// stereo signed 16-bit PCM at 48 kHz unless [media.WithRateHz] asks for
// another rate. [Module.Metadata] reports the module title.
//
// # Clocks
//
// [WithClock] selects the timing and mixer. The default, [IdealClock], keeps
// a continuous tracker tempo. [SoundBlasterClock] and [GravisClock] use the
// timing and mixer of the Scream Tracker 3.21 Sound Blaster Pro and Gravis
// UltraSound drivers. The native mixers use 8-bit mono samples, even when the
// module has stereo or 16-bit samples, and need mono or front stereo output.
//
// # Support
//
// [ProfileName] names the supported profile: uncompressed PCM and melodic
// AdLib. PCM samples can be 8-bit or 16-bit, signed or unsigned, mono or
// stereo, and looped. A packed sample fails to load. Melodic AdLib
// instruments play on the nine melodic AdLib channels. AdLib drum
// instruments load but stay silent, and the AdLib drum channels are skipped.
package s3m
