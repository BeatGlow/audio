// Package dsf reads and writes DSF files.
//
// The demuxer turns the stored blocks (4096 bytes per channel, earliest bit in
// the least significant bit) into packets of channel-interleaved bytes with the
// earliest bit first, which is the [media.DSDSource] layout. Each packet is one
// block group of 32768 one-bit samples per channel, and every packet is a sync
// point. Ticks are one-bit samples and [media.Stream.Frames] is the exact sample
// count.
//
// A random-access input also supports seeking, which lands on the start of the
// block group that holds the target, and reads the trailing ID3v2 tag as
// file-level metadata. A forward-only input reads the audio only. A leading
// ID3v2 tag is read through [github.com/BeatGlow/audio/media/container/id3]. The
// trailing tag is read here.
//
// The muxer writes packets back as blocks and pads the last block with 0x96.
// With a declared frame count it writes the header first and needs no seeking.
// Without one it needs a destination that can seek and rewrites the header at
// Finish. It stores no tags, and strict metadata fails with
// [media.ErrUnsupportedOption] when there is any.
//
// Probing reads the first 32 bytes. Opening reads the first 80 bytes (DSD
// and fmt chunks) and the 12-byte data chunk header that follows. With
// random access and unless [media.MetadataNone] is set it also reads the ID3
// tag that the header points to, near the end of the file. Text frames are
// read in full and only the start of each picture frame, so
// [media.MetadataTextOnly] drops the picture entries without reading less.
// The cost does not depend on the audio length. There is no
// [media.StreamLengther], because the length comes from the header.
// Forward-only input reads the same header sequentially and no tag.
package dsf
