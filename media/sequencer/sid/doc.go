// Package sid plays PSID and RSID tunes.
//
// It runs the tune's 6510 code on an emulated Commodore 64 and renders its
// SID chips.
//
// The registered sequencer plays the default subtune of a tune with the
// chip model and clock named in the header. [Load] takes options for the
// subtune, the chip model, the length database and an explicit length.
//
// # Length
//
// The length comes from [WithDuration], else from a Songlengths database
// passed to [WithSongLengths], else from the song length table of a version 5
// file, else from the built-in Songlengths database ([BuiltinSongLengths]).
// A tune with no length from any of these starts a background scan when
// [Module.NewSource] is called: a
// fresh copy of the tune runs without audio on its own machine, much faster
// than real time, until it falls silent for good or repeats. The stream then
// ends at the start of the silence, or after one pass of the loop without
// the intro. Playback does not wait for the scan; the source implements
// [LengthWaiter] for callers that need the length first. A tune the scan
// cannot place within 15 minutes of tune time plays on without end.
// Cancelling the context passed to NewSource stops the scan.
//
// # Metadata
//
// [Module.Metadata] reports tags in the namespace "SID" ([Name]): "title",
// "author" and "released" from the header, "subtune" and "subtunes" for the
// chosen subtune and the count, "model" with the SID models, comma
// separated, "clock" with PAL or NTSC, "fm" with YM3526 for a tune that
// needs the FM Sound Expander, and "length" with the known length as
// minutes, seconds and milliseconds (3:05.250).
//
// # Stereo
//
// A tune with one SID is mono: both channels carry the same samples. When
// panning is on, a PSID or RSID version 5 header says how: its
// panning layout (Standard, L/C/R, Center First, Fully Centered) and panning
// mode (Direct, Reverse, Group, Spread) place every chip, up to 15, left,
// center or right, as the HVSC SID file format document tabulates them. A
// version 5 header that leaves both fields zero is Standard and Direct: the
// chips alternate left and right, so three chips are left, right and left.
//
// The PSID v2, v3 and v4 headers say nothing about panning, so the order of
// the chips is the only information. At full width, two chips go hard left
// and hard right, as sidplayfp sends them, and three chips go left, center
// and right, as sidplayfp does. The v3 and v4 headers hold at most three
// chips.
//
// Panning is off by default: every chip is mixed to both channels. Most
// tunes with several SIDs use the extra chips for more voices, such as melody
// on one chip and percussion on another, and sound split apart when panned.
// No header can tell such a tune from one written for stereo, the version 5
// default layout included. [WithStereo] turns panning on; a width of 0.3 lets
// each chip lean to its side and be heard about 4 dB lower on the other.
//
// A tune whose chips are all centered, by a Fully Centered layout, is the mono
// mix at every width.
//
// The pan law is equal power. A chip at pan angle theta, from 0 (left) to
// pi/2 (right), has gains cos(theta) and sin(theta), so a hard-panned chip
// keeps unity on its side and a centered chip is 3 dB down on each side.
// No gain exceeds 1, and the mono mix sums all chips at unity on both sides,
// so a channel never peaks above the mono mix and panning adds no clipping.
// [WithStereo] scales the pan positions, so a centered chip stays centered;
// at width 0 the gains are renormalized to unity on both sides and the
// output is the mono mix, sample for sample.
//
// # Limits
//
// A tune with a second or third SID (PSID version 3 and 4) plays all of
// its chips, mixed or panned as described under Stereo; version 5 tunes play
// up to 15. PSID tunes that need PlaySID samples are not supported.
//
// # FM Sound Expander
//
// A version 5 tune with the FM OPL flag (flags bit 11) gets the FM Sound
// Expander cartridge: a Yamaha YM3526 (OPL) at 3.579545 MHz in the I/O 2
// page $DF00-$DFFF. Writes with address line A4 low select a register and
// writes with A4 high write it, as at $DF40 and $DF50; reads with A5 high and
// A4 low, as at $DF60, return the status register with the two timer flags,
// and other reads return $FF. The timers also drive the CPU IRQ line. The
// chip's mono output is mixed into both channels at a level of our own
// choosing (16-bit full scale to full scale), as no source gives one.
// Such a tune is not scanned for its length, as the scan follows the SIDs
// only: without a length from a database, the song length table or
// [WithDuration], it plays on without end. Without the flag $DF00-$DFFF is
// open bus.
//
// # Machine
//
// PSID tunes run on a C64 with small stand-ins for the KERNAL and BASIC
// ROMs: the interrupt entries and the jump table work, and nothing else is
// there. RSID tunes expect a real C64 with its KERNAL and BASIC, so they run
// on the original ROMs. The package does not ship them: pass them with
// [WithROMs] or name their directory in BEATGLOW_SID_ROMS ([ROMEnv]);
// without them [Module.NewSource] fails with [ErrNoROMs]. The machine starts
// through the KERNAL reset vector,
// reaches the BASIC READY prompt and then runs the tune. An RSID tune with
// the C64BASIC flag is a BASIC program. It is loaded at its load address, the
// BASIC pointers are set as a LOAD leaves them, the subtune number (counted
// from 0) is stored at $030C, where SYS takes the A register from, and RUN is
// typed on the keyboard. The program, and the BASIC interpreter with it, then
// run at the speed of the real machine: a program that draws or computes
// before it plays is silent for just as long.
package sid
