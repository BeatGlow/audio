// Package alac decodes and encodes Apple Lossless.
//
// [media.Stream.Config] is the 24-byte ALACSpecificConfig, the magic cookie
// without its atom header. A packet is one frame of up to 4096 sample frames,
// and [media.Stream.TimeBase] is the sampling rate. Packets do not depend on one
// another, so decoding needs no pre-roll.
//
// The decoder emits [audio.Buffer] of int32 at the configured depth (16, 20, 24
// or 32 bits), with one to eight channels in ALAC channel layout order. It
// returns an error for a damaged packet.
//
// The encoder takes the same depths and layouts in any plane order that holds
// the right speakers. Before the first packet, [media.Stream.Config] leaves the
// largest packet size unknown. After [media.PacketEncoder.Flush] it holds the
// size, and [media.Stream.Frames] is the number of frames written.
package alac
