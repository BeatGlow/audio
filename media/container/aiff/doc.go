// Package aiff reads and writes AIFF and AIFF-C files.
//
// One demuxing container opens both forms. Writing needs a choice, because
// AIFF-C names its sample encoding with a compression code that a codec ID alone
// cannot always pick. The package therefore registers three muxing containers:
//
//   - "aiff" ([Name]) writes plain AIFF with signed big-endian PCM of 1 to
//     32 bits.
//   - "aifc" ([AIFC]) writes AIFF-C and picks the compression code from the
//     codec: NONE for big-endian PCM, sowt, fl32, fl64, alaw, ulaw and ima4.
//   - "aifc-twos" ([AIFCTwos]) writes AIFF-C with the twos code for 16-bit
//     PCM, which "aifc" writes as NONE.
//
// The container reads and writes the CHAN channel description and the ID3 chunk.
// It reads the INST base note and sustain loop, with its MARK markers, into
// [media.Stream.Sampler].
// Reading needs random access and returns [media.ErrSeekRequired] for
// forward-only input. A leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
package aiff
