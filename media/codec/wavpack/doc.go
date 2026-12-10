// Package wavpack decodes WavPack PCM.
//
// A packet is one group of WavPack blocks as stored: the blocks of every channel
// pair for one span of frames. Every packet is a sync point, so decoding needs
// no pre-roll. [media.Packet.PTS] is the index of the first frame,
// [media.Packet.Duration] is the number of frames, and [media.Stream.TimeBase]
// is the sampling rate.
//
// [media.Stream.Config] is the 32-byte header of the first block that holds
// audio, followed by zero or more block metadata records that describe the
// stream: the channel information record (ID 0x0d), the sample rate record
// (0x27) and the channel identity record (0x2b). The decoder takes the rate, the
// channel layout and the sample format from it.
//
// When a packet holds a correction block after a hybrid block, the decoder
// combines them and restores the original samples. A correction block that does
// not match its main block fails the packet. Without a correction block the
// decoder emits the lossy samples.
//
// The decoder emits [audio.Buffer] of int32 at the stream's valid bit depth,
// right-justified and signed, and of float32 for floating-point streams, which
// keep their original IEEE bits when lossless. The buffers stay valid until the
// next Decode call. It verifies every block's checksum.
package wavpack
