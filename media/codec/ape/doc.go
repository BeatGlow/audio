// Package ape decodes Monkey's Audio.
//
// A packet is one APE frame. Every frame is a sync point, so decoding can start
// at any packet and needs no pre-roll. [media.Packet.Duration] is the number of
// sample frames in the frame, [media.Packet.PTS] is the index of its first
// sample frame, and [media.Stream.TimeBase] is the sampling rate.
// [media.Packet.Data] starts with one byte, the bit offset of the frame within
// the whole 32-bit words that follow it. The ape container produces this form.
//
// # Stream.Config
//
// [media.Stream.Config] holds the first bytes of the APE file as stored. For
// version 3.98 and later that is the descriptor followed by the audio header,
// normally 52 and 24 bytes. For older files it is the 32-byte header, then 4
// bytes of peak level when flag bit 2 is set, then 4 bytes of seek table size
// when flag bit 4 is set. The seek table, the stored WAVE or AIFF header and the
// audio are not part of it. Config of any other length fails.
//
// # Decoding
//
// [media.Stream.Format] gives the channel layout. The container takes it from
// the WAVE or AIFF header stored in the file, and the decoder uses the default
// layout for the channel count when it is empty. The decoder emits
// [audio.Buffer] of int32 at the stored bit depth (8-bit samples are signed) and
// of float32 for floating-point streams, borrowed until the next Decode call. It
// verifies each frame's CRC or sample sum.
package ape
