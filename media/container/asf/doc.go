// Package asf reads Windows Media Audio from ASF files.
//
// The demuxer offers the first audio stream whose WAVEFORMATEX format tag is a
// WMA variant (version 1, version 2, Pro, Lossless or Voice).
// [media.Stream.NativeID] is the format tag, written as 0x0161, and
// [media.Stream.Config] is the whole WAVEFORMATEX with its extra data. Encrypted
// and interleaved streams are unsupported.
//
// A packet is one codec block of the format's block alignment. The demuxer
// splits and joins ASF media objects. ASF carries no sample counts, so a block's
// time is known only when the demuxer has counted the stream: the first packet
// after open or a seek has a [media.Packet.PTS], and the others report
// [media.NoTime]. Ticks are samples, and [media.Stream.Frames] is
// [media.NoTime]. [media.StreamLengther] gives the exact length of a version 1
// or 2 stream by counting the frames in every superframe without decoding them.
//
// # Seeking
//
// Versions 1 and 2 without noise substitution, and without variable block
// lengths when they have no bit reservoir, seek to any superframe that starts a
// frame. The first seek, and a request for the length, counts every superframe
// once and keeps checkpoints at least 4096 samples apart.
// [media.PacketSeeker.SeekPacket] lands at a checkpoint at or before the target,
// so a seek is exact once the reader drops the samples before it.
//
// The other formats carry state from block to block, so their seeks restart at
// the first packet and read forward.
//
// Reading needs random access and returns [media.ErrSeekRequired] for
// forward-only input. Tags are file-level metadata: the content description and
// the extended content and metadata objects. A leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
package asf
