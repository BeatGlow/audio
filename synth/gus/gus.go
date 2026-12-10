// Package gus loads Gravis UltraSound patches into a [synth.Wavetable].
//
// A patch is a "GF1PATCH110" (or "GF1PATCH100") file, the instrument format
// of the GF1 chip on the UltraSound card: a 129 byte header, an instrument
// header, a layer header and then the wave samples, each a 96 byte header
// followed by its PCM data. [LoadPatch] reads one patch file. [LoadConfig]
// reads a TiMidity style configuration file that assigns patch files to
// General MIDI programs and drum keys, and returns a bank for the engine.
//
// # Patch conversion
//
// Only the first instrument and its first layer are used, as players do for
// General MIDI patch sets; the other instruments and layers are counted in
// [Info]. Every wave sample becomes one or more [synth.Region] values:
//
//   - Samples are 8 or 16 bit, signed or unsigned, and become float32.
//     Sizes are in bytes. A 16 bit wave with an odd size loses its last byte.
//   - The low and high frequencies, in milliHz, give the key range: a key is
//     in the range when its equal tempered frequency (A4 = 440 Hz, with a
//     tolerance of 1 milliHz) lies between them. Each key plays the first
//     wave of the layer that contains it. A key in no range plays the wave
//     with the closest range, so the lowest and highest waves extend to the
//     ends of the keyboard.
//   - The root frequency becomes RootKey, its nearest key, and Tune, the
//     remaining offset in cents. The sample rate is the rate at which the
//     recorded pitch sounds. The tune field of the wave header is not used.
//   - The balance 0 to 15 is the pan: 0 is hard left, 15 hard right, and
//     (balance-7.5)/7.5 in between.
//   - The scale factor, 1024 for 100 cents per key, becomes ScaleTuning. The
//     scale frequency, a key number, is the key at which the pitch is
//     unscaled; for another factor, Tune moves the pivot from RootKey to it.
//   - Loop points are bytes in the wave data. They are divided by the sample
//     size, and the 4 bit fractions, in sixteenths of a frame, are rounded to
//     the nearest frame. A loop is used when the mode byte has the loop bit
//     and the start is before the end, within the sample. A loop continues
//     after note off, while the release fades the voice, as on the card.
//
// # Envelope
//
// The volume envelope has six points. Each has an offset, 0 to 255, in
// steps of 1/16 octave of amplitude (20*log10(2)/16 = 0.376 dB, so 255 is
// full scale and 0 is 96 dB down), and a rate byte: the two high bits are
// the range r and the six low bits the increment n. Point i is reached from
// the previous level, which is 0 at note on, at n/8^r/16 offset steps per
// output sample at 44100 Hz, so n*44100/(16*8^r) steps per second. An
// increment of 0 counts as 1. These constants are derived from the way
// other players convert the rates and are approximate; with them, typical
// freepats rates give attacks of a few milliseconds and releases of a
// fraction of a second.
//
// With the envelope bit and the sustain bit set, points 1 to 3 are the
// attack, decay and sustain, and the voice holds the level of point 3 until
// note off. Points 4 to 6 are the release. The engine envelope is a delay,
// attack, hold, decay, sustain and release with a different shape, so it is
// approximated:
//
//   - The attack is the time to reach the highest of the first three levels
//     (linear in amplitude in the engine, logarithmic on the card).
//   - [synth.Region.Attenuation] is the distance of that peak from 255 in dB.
//   - The sustain is the drop from the peak to point 3 in dB, and the decay
//     is the time of the rest of the path to point 3, stretched to the
//     engine's time for 100 dB.
//   - The release is the time to walk from point 3 through points 4 to 6,
//     stretched to the time for 100 dB; the engine continues to silence at
//     that slope. If the levels do not fall, the release is 5 ms.
//
// Without the sustain bit the whole path of the six points plays as the
// attack and decay, ending at the level of point 6, and the release is
// computed as above from points 3 to 6. Without the envelope bit the voice
// has no envelope and a 20 ms release.
//
// # Vibrato and tremolo
//
// For each of the two the sweep, rate and depth bytes become an LFO. The
// rate byte is in 1/38 Hz. The sweep, which fades the effect in on the card,
// becomes the LFO delay of sweep/38 seconds. A depth of 255 is 100 cents of
// vibrato ([synth.Region.VibLFOToPitch]), and the tremolo depth d is
// 20*log10(1+d/256) dB of swing ([synth.Region.ModLFOToVolume]), about 6 dB
// at 255. These scales are approximate. Nothing is set when the rate or the
// depth is 0.
//
// # Not supported
//
// These are parsed and counted in [Info], and not played as the card does:
// bidirectional loops and backward playback (the sample plays forward), the
// clamped release bit, the master volume of the header, the voices and
// channels fields, and the tune field.
//
// # Leniency
//
// The header text must be "GF1PATCH110" or "GF1PATCH100" followed by
// "ID#000002"; the NUL bytes after them are not checked. A zero sample rate
// becomes 44100 and a zero root frequency 261.626 Hz (key 60). A last wave
// whose data is cut short by the end of the file is kept as far as it goes.
// Waves without data are dropped. Anything else that is malformed wraps
// [ErrFormat].
package gus

import (
	"errors"
	"fmt"
	"io"
)

// ErrFormat reports a malformed patch or configuration.
var ErrFormat = errors.New("gus: invalid patch")

func errf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, args...)...)
}

// ioErr maps a short read to ErrFormat and passes other I/O errors through.
func ioErr(err error, what string) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errf("truncated %s", what)
	}
	return fmt.Errorf("gus: reading %s: %w", what, err)
}
