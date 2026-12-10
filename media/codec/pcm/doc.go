// Package pcm decodes and encodes uncompressed PCM.
//
// Each exported [Codec] constant names a sample type, a storage width and a byte
// order, and can be passed to [media.NewWriter]. A packet holds whole
// interleaved frames in that storage. The valid bit depth comes from
// [media.Stream.Format], and integer samples are left-justified in the storage
// width, as WAVE and AIFF store them. [media.Stream.Config] is empty.
//
// Integer PCM decodes to [audio.Buffer] of int32, right-justified at the valid
// depth. Unsigned 8-bit PCM keeps its offset binary values. Float PCM decodes to
// [audio.Buffer] of float32 or float64.
//
// Encoders take [audio.Buffer] of int32 for signed PCM, of uint32 for unsigned
// PCM and the matching float buffer for float PCM. Every packet except the last
// holds the same number of frames.
package pcm
