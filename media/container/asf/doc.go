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
//
// Probing reads the first 30 bytes. Opening reads the whole header object:
// every object header in it (24 bytes each, at most 4096), the file
// properties, the audio stream properties and, unless [media.MetadataNone]
// is set, the content description, extended content and metadata objects in
// full (4 MiB in all). It then reads the 50-byte data object header. The
// cost depends on the size of the header, not on the file size. The reader
// has no artwork, so [media.MetadataTextOnly] changes nothing.
// [media.StreamLengther] reads every packet of the data object to count the
// frames of a version 1 or 2 stream, which grows with the file size, and
// reads nothing for other formats. [media.Probe] does not call it, so a probe
// of a version 1 or 2 stream reports the length as [media.NoTime].
// Forward-only input fails with
// [media.ErrSeekRequired].
package asf
