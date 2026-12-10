// Package g711 decodes and encodes G.711 A-law and mu-law.
//
// A packet holds one 8-bit code per sample, interleaved by channel.
// [media.Stream.Config] is empty. The decoder emits signed 16-bit PCM as
// [audio.Buffer] of int32. The encoder takes the same and emits packets of a
// fixed number of frames, except the last.
//
// [ALaw] and [MuLaw] are [Codec] values that can be passed to [media.NewWriter].
package g711
