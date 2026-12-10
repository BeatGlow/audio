// Package mod plays ProTracker and compatible MOD files.
//
// # Formats
//
// [Parse] reads 31-sample modules with the four-channel Amiga signatures
// "M.K.", "M!K!" and "N.T.", and PC multichannel modules with the
// signatures "1CHN" to "9CHN" and "10CH" to "32CH" or "10CN" to "32CN".
// Samples are signed 8-bit PCM. Any other signature is rejected, so
// 15-sample SoundTracker modules and variants such as StarTrekker "FLT4"
// do not load. A file over 256 MiB is rejected.
//
// [Pattern] holds the first four channels of each row. [Module.PatternCell]
// and [Module.ChannelCount] reach the other channels of a PC module.
//
// # Replay
//
// [NewReplay] takes [Option] values that choose the engine, the [Dialect]
// and the [Timing]:
//
//   - [WithPaula] selects the Paula engine, with word DMA and band-limited
//     sample stepping. [WithSoftware] selects the software engine with linear
//     interpolation. PC signatures need the software engine and fail with
//     Paula.
//   - [WithDialect] selects [ProTracker] 2 or [NoiseTracker] 2 effect and
//     song flow rules. The header picks NoiseTracker for "N.T." and
//     ProTracker otherwise, so an older NoiseTracker song saved as "M.K."
//     needs WithDialect(NoiseTracker).
//   - [WithTiming] selects [PALCIA], [PALVBlank] or [NTSCVBlank].
//     [DefaultTiming] is PAL CIA for ProTracker and PAL VBlank for
//     NoiseTracker. NoiseTracker with PAL CIA is rejected. NTSC uses a
//     nominal 60 Hz display interrupt and the NTSC Paula clock.
//
// Without options, an Amiga signature uses Paula and a PC signature uses
// the software engine, which mixes up to 32 channels to stereo.
//
// # Registration
//
// [Sequencer] is built with sequencer.New and registered with the media
// package from this package's init function. The media/sequencer/all
// bundle imports this package for that side effect. The registered
// sequencer reads ".mod" files and replays them as [NewReplay] does
// without options. It renders stereo signed 16-bit PCM at 48 kHz unless
// the caller sets another rate, and reports the module title as metadata.
// Call [NewReplay] directly for another engine, dialect or timing.
package mod
