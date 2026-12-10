// Package dts reads DTS elementary streams and DTS-HD files.
//
// A plain stream (.dts) is a bare run of access units with no header and no
// index. A DTS-HD file (.dtshd) wraps such a stream in chunks. The reader takes
// the stream from STRMDATA and the audio description from AUPR-HDR when it has
// one. The access units follow ETSI TS 102 114.
//
// A packet is one access unit, as the codec expects it. Ticks are samples at the
// decoded rate. A packet is [media.Packet.Sync] when a decoder can start there:
// every Core frame, and an XLL frame that has a synchronization point. Units
// before the first Sync unit are dropped. [media.Packet.Offset] counts from the
// start of the input. [media.Stream.Format] carries the format the decoder
// reports for the first unit.
//
// Only the 16-bit big-endian word packing of the Core is supported. A stream in
// the little-endian or 14-bit packing opens with an error that matches
// [media.ErrUnsupported], as does a stream the codec cannot decode, such as an
// extension that carries no XLL. A damaged unit ends the stream with an error:
// the demuxer does not resynchronize.
//
// A DTS-HD file with an AUPR-HDR chunk gives its length: [media.Stream.Frames]
// is the original sample count and [media.Stream.PreSkip] the initial padding. A
// plain stream gives no length, so Frames is [media.NoTime]. On random-access
// input, the first frame count or [media.PacketSeeker.SeekPacket] scans the
// stream once to index the Sync units, so the count is exact for a plain stream
// and a seek lands on the last Sync unit at or before the target. Forward-only
// input reads forward, neither seeking nor counting.
//
// The DTS-HD file info is not read as metadata. A leading ID3v2 tag is read
// through [github.com/BeatGlow/audio/media/container/id3].
package dts
