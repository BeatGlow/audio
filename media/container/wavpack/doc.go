// Package wavpack reads WavPack files.
//
// The container holds one stream, either PCM or one-bit DSD.
//
// # PCM
//
// A packet is one group of blocks as stored: the blocks of every channel pair
// for the same span of frames. Ticks are frames, [media.Stream.Frames] is the
// declared length ([media.NoTime] when the file does not declare it), and every
// packet is a sync point. With random access input the demuxer implements
// [media.PacketSeeker] by scanning block headers from the start of the file.
//
// [media.Stream.Config] is the first block that holds audio, cut to its 32-byte
// header, followed by the metadata records that describe the stream (channel
// information 0x0d, sample rate 0x27 and channel identity 0x2b), when the file
// has them.
//
// A hybrid file stores a lossy stream and an optional correction stream. When
// the first block is hybrid, the demuxer asks [media.DemuxOptions.OpenFile] for
// the sibling file with the input's base name and the extension ".wvc". When it
// exists, each hybrid block in a packet is followed by its correction block, and
// the decoder restores the original samples. Without it, the packets hold the
// lossy stream only. A correction file that is found must match the main file: a
// mismatched block or a truncated file fails ReadPacket.
//
// # DSD
//
// WavPack stores DSD either as raw bytes or compressed with its own range coder,
// and the demuxer expands both. Its packets hold up to 4096 bytes per channel,
// channel-interleaved with the earliest bit first. Ticks are one-bit samples,
// [media.Stream.Frames] is the exact sample count, and every packet is a sync
// point. DSD input is read forward only.
//
// The demuxer reads no tags. Files from before WavPack 4 and files with a
// wrapper are not handled. A leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
//
// Probing reads the first 32 bytes (the block header). Opening reads blocks
// from the start in full, with their metadata, up to and including the first
// block that holds audio, and for DSD the whole first block group. The cost
// does not depend on the file size. A hybrid file with
// [media.DemuxOptions.OpenFile] also opens the ".wvc" file but reads nothing
// from it. The demuxer reads no tags, so [media.MetadataTextOnly] and
// [media.MetadataNone] change nothing, and it has no [media.StreamLengther]:
// the length comes from the block header. Forward-only input reads the same
// blocks sequentially.
package wavpack
