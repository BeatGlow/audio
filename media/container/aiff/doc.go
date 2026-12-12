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
//
// Probing reads the 12-byte FORM header and walks chunk headers (8 bytes
// each, at most 64) to read the 18 bytes of the COMM chunk. Opening repeats
// that walk for COMM, CHAN, SSND, INST and, for a loop, MARK. Unless
// [media.MetadataNone] is set it then walks every chunk header of the file
// (at most 4096) and reads the text chunks and the ID3 chunk in full. The
// sound data is not read, so the cost depends on the number of chunks and
// the size of the tags, not on the audio length. Only the start of each ID3
// picture frame is read, so [media.MetadataTextOnly] drops the picture
// entries without reading less. There is no [media.StreamLengther], because
// COMM gives the length. Forward-only input fails with
// [media.ErrSeekRequired].
package aiff
