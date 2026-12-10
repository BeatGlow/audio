// Package sid emulates the digital core of the MOS 6581 and 8580 SID sound
// chip: three voices (phase accumulator, waveform generators, noise LFSR,
// envelope generator), the register file and the raw digital outputs. The
// combined-waveform values plug in through [Combiner]. The analog output
// stage (voice DACs, filter, volume stage and the C64 board filter) is the
// [AnalogMixer], the default [Mixer].
//
// The chip is lazy. It keeps a cycle count and every [Chip.Read],
// [Chip.Write] and [Chip.Clock] first catches up to the CPU cycle it is
// given. Catching up steps the oscillators arithmetically between discrete
// events (sync edges, noise clocks, envelope ticks), so idle time is cheap.
// [Chip.Output] gives one sample per cycle. It generates the waveforms and
// envelopes of runs of cycles between discrete events in bulk (with NEON or
// SSE2 kernels where available) and hands them to a [Mixer] as a [Block].
//
// # Timing convention
//
// The chip state "at cycle c" is the state after c clock steps (cycles 0 to
// c-1). A read at cycle c sees that state. A write at cycle c is applied
// before the step of cycle c, so it first acts in that step. The data sheet
// gives no finer figure. Gate-to-envelope latency and similar sub-cycle
// delays are not modeled (U).
//
// # Sources
//
// The code is written from published descriptions and from black-box runs
// of a reference emulator. No emulator source was read.
//
//   - MOS 6581 SID data sheet (Commodore Semiconductor Group, 1982):
//     register map, 24-bit accumulator, waveform definitions (triangle,
//     sawtooth, pulse with 12-bit width, noise), test bit, sync and ring
//     modulation sources (voice 1 from voice 3, 2 from 1, 3 from 2), the
//     envelope attack, decay and release time table, sustain nibble, the
//     OSC3 and ENV3 read registers, POTX and POTY.
//   - Bob Yannes (SID designer), interview by Andreas Varga, August 1996:
//     the envelope generator is a counter with a programmable period
//     feeding an 8-bit counter, the exponential decay is made by changing
//     that period, the DAC widths and the volume register digi.
//   - libsidplayfp SID_schematics wiki (die analysis by Leandro Nini,
//     Dieter Mueller and others): noise LFSR taps at bits 17 and 22, noise
//     output taken from bits 20, 18, 14, 11, 9, 5, 2 and 0, clocked by the
//     rising edge of accumulator bit 19; the 15-bit rate counter and its
//     wrap; exponential counter thresholds 93, 54, 26, 14 and 6; the DAC
//     ladders; the waveform selector; bus value decay of unmapped reads.
//   - 6502.org forum thread "Understanding the SID" (2016 to 2018): the
//     discussion behind the wiki, including the missing DAC terminator on
//     the 6581.
//   - libsidplayfp combined-waveforms README: the waveform selector and the
//     noise write-back of combined waveforms.
//   - VICE bug tracker, bugs 746 (noise write-back, test bit) and 1887
//     (6581 combined waveforms clear the oscillator MSB).
//   - Codebase64, "Classic hard restart and about ADSR in general": the
//     ADSR delay bug.
//   - Hermit's "SID-Article": the rate counter periods and the exponential
//     counter periods 1, 2, 4, 8, 16 and 30.
//   - A. Lankila, "6581 distortion" page (2008 to 2009): the 6581 filter
//     hypotheses.
//
// The combined waveforms ([CombineFitted]), the DAC ladders (dac.go) and
// the analog parameters (analog.go) were fitted to black-box output of
// libresidfp 1.3.0, driven through its public API with register logs. The
// method of each fit is in its file.
//
// Labels in the comments mark the evidence of each detail: S for a
// specification, data sheet or patent, W for a weaker source (wiki, forum,
// interview, or a black-box run of a reference emulator), C for our own
// choice where the sources are silent or disagree, and U for unknown.
//
// # Maintainer harnesses
//
// The tests in analog_fit_test.go, analog_explore_test.go,
// analog_tune_test.go, analog_ref_test.go, combine_ref_test.go and
// ref_test.go are maintainer harnesses that fit or compare against the
// black-box reference. They skip unless BEATGLOW_SIDREF names the harness
// directory; the fits in analog_fit_test.go and analog_explore_test.go also
// need BEATGLOW_SIDFIT.
package sid
