// Package tta decodes and encodes True Audio (TTA1).
//
// The format is described at
// https://tta.sourceforge.net/en/tta-format-description/. A packet is one TTA
// frame as stored in a file: the bit stream followed by its CRC-32. Every frame
// is a sync point, so decoding needs no pre-roll. [media.Stream.TimeBase] is the
// sampling rate.
//
// [media.Stream.Config] is the 22-byte TTA1 file header as stored. Its sample
// frame count is zero when unknown, and the decoder then relies on
// [media.Packet.Duration] for the length of the last frame. Encrypted streams
// (format 2) are rejected with [ErrEncrypted], which also matches
// [media.ErrUnsupported].
//
// The decoder emits [audio.Buffer] of int32 at 8, 16 or 24 bits (8-bit samples
// are emitted centered on zero), with one to eight channels in the WAVE order
// for the count, because TTA1 stores no channel mask. It verifies the CRC and
// that the bit stream ends where the length says it should.
//
// The encoder takes [audio.Buffer] of int32 with the same depths and channel
// counts, in any plane order. It stores the channels in WAVE order when the
// layout is a permutation of it, and in the given order otherwise. Before the
// first packet, [media.Stream.Config] holds a header with the declared length
// (zero when unknown). After [media.PacketEncoder.Flush] it holds the real
// length, and [media.Stream.Frames] is the number of sample frames written.
package tta
