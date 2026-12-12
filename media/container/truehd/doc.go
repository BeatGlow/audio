// Package truehd reads standalone Dolby TrueHD streams.
//
// A standalone stream is a bare run of access units, each starting with its own
// length word, with an optional 16-byte timestamp header in front of the first
// one. The demuxer skips the timestamp header. It reads forward only, because
// the stream has no index and no length, so it neither seeks nor counts frames.
// It accepts any input, random access or not.
//
// A packet is one access unit, as the length word frames it. The stream's first
// access unit must carry a major sync. The demuxer marks a packet
// [media.Packet.Sync] when it carries one, because a decoder can start only
// there, and takes the duration of each packet from the rate code of the latest
// major sync: 40, 80 or 160 samples at 48, 96 or 192 kHz, and the same at the
// 44.1 kHz family. Ticks are samples at the stream's rate. [media.Packet.Offset]
// counts from the start of the input, so the first packet's offset is 16 after a
// timestamp header.
//
// [media.Stream.Format] carries the channel layout of the decoded stream, which
// the demuxer takes from the first access unit by decoding it. For a stream with
// object substreams that is the channel-based presentation. Opening fails with
// an error that matches [media.ErrUnsupported] when the input does not start
// with a major sync or the decoder cannot handle the first access unit, and with
// a malformed-stream error when the first access unit is damaged. Later problems
// surface from ReadPacket or from the decoder, after every packet before them.
// The demuxer does not resynchronize: a damaged length word ends the stream with
// an error.
//
// Standalone streams carry no metadata of their own. The demuxer does not parse
// ID3 itself. The package imports
// [github.com/BeatGlow/audio/media/container/id3], which skips leading ID3v2
// tags and reports them as metadata.
//
// Probing reads the first 24 bytes (an optional timestamp and the major sync
// word). Opening reads the first access unit through a buffer of 16 KiB. The
// cost does not depend on the file size. The demuxer reads no tags of its
// own, so [media.MetadataTextOnly] and [media.MetadataNone] change nothing,
// and it has no [media.StreamLengther]. Forward-only input is probed from
// its first 64 KiB the same way.
package truehd
