// Package scan finds the length of a SID tune that has no Songlengths entry.
//
// A Stepper plays a fresh, independent copy of the tune one slice at a time
// and returns the SID register writes of each slice. Start scans in a
// background goroutine, much faster than real time and without audio output,
// and reports a Result through the Handle. The scan never touches the
// caller's playback state and stops at Config.Limit of tune time (15 minutes
// by default) or when its context ends.
//
// # Slices
//
// A slice should be one play call: the interval of the vertical blank or of
// the CIA timer that drives the play routine, with the same phase every time.
// Fixed slices that do not match the play rate still work for silence, but
// the loop rule needs the writes of a slice to repeat exactly.
//
// # Silence
//
// The scanner replays the writes into its own digital SID core and reads the
// three envelopes at the end of every slice. A slice is silent when, for every
// chip, the master volume is 0 during the whole slice or all three envelopes
// are 0 at its end. The tune ends where the first slice of a silence of
// Config.SilenceFor (5 s) begins. Silence before the first audible slice does
// not count, so a tune with a long silent intro is not cut to length 0.
//
// # Loop
//
// Every slice is reduced to a hash of its ordered (chip, register, value)
// writes. Cycle offsets inside the slice are ignored, and so are registers
// that do not affect the sound (the read-only registers). A loop with period
// P slices and start S exists when the hash of slice i equals the hash of
// slice i+P for every i from S through the current slice, and all of these
// hold:
//
//   - the repeated span, from S to the current slice, covers at least
//     Config.Copies periods (2 by default: the block and one repeat);
//   - the span is at least Config.MinSpan long (40 s by default), so a short
//     pattern repeated a few times is not taken for the song loop;
//   - the period is at least Config.MinPeriod (2 s by default);
//   - the period holds at least Config.MinDistinct different slice hashes (4
//     by default), so a stuck player that writes the same thing every frame
//     is not a loop.
//
// Candidate periods come from repeated shingles, the hash of 8 slices in a
// row, that have occurred at most 16 times before. Each candidate is followed
// with one comparison per slice until it fails or meets the rule. A tune whose
// every 8 slices recur more often than that has no rare shingle to anchor a
// period and is not reported as a loop.
//
// The smallest P that meets the rule first wins, and S is the earliest start
// for that P. The length is P, one full pass without the intro. The result
// still reports S as Intro and P as Period.
package scan
