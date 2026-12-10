// Package wma decodes Windows Media Audio.
//
// One codec covers every variant that the format tag in [media.Stream.Config]
// names: WMA version 1, version 2, Pro, Lossless and Voice. Config holds the ASF
// WAVEFORMATEX as stored, with its extra data. The decoder takes everything from
// it and ignores the rest of [media.Stream.Format].
//
// A packet is one superframe, a codec block of the block alignment. The number
// of samples it yields depends on the bit stream and on the blocks before it, so
// packets carry no duration, and the decoder emits nothing for its first block
// while it primes. [media.Stream.TimeBase] is the sampling rate.
//
// Version 1, version 2, Pro and Voice emit [audio.Buffer] of float32. Lossless
// emits [audio.Buffer] of int32 at its stored depth. Buffers are borrowed until
// the next Decode call. Pro with the low bit rate extension is reported as
// unsupported.
//
// Streams without noise substitution whose frames do not depend on the window
// sizes of the frame before need no pre-roll. [media.PreRoller] reports zero for
// them. The other variants, and noise-substituted version 2 streams, depend on
// state that accumulates over the whole stream, so their pre-roll is unbounded
// and the reader decodes forward from the first packet.
package wma
