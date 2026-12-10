// Package flac decodes and encodes FLAC.
//
// A packet is one FLAC frame, from its sync code through its CRC-16.
// [media.Stream.Config] is the 34-byte STREAMINFO body of RFC 9639 section 8.2,
// without the metadata block header. The channel layout comes from
// [media.Stream.Format]. FLAC stores the channels of a frame in file order, and
// the codec reorders between that order and the layout, so packets are always in
// file order and blocks always in layout order.
//
// The decoder takes signed PCM of 4 to 32 bits and emits [audio.Buffer] of int32
// at the depth of STREAMINFO. It verifies both frame checksums, checks each
// frame against STREAMINFO, and rejects a packet with bytes after the frame.
//
// The encoder takes [audio.Buffer] of int32 with 8 to 32 bits and 1 to 8
// channels and writes fixed 4096-sample blocks. It computes the MD5 checksum
// only when [media.EncodeOptions.FinalConfig] is set, since only a rewrite of
// STREAMINFO stores it. [media.Stream.Config] before the first packet has the
// declared length, if any, and zero frame sizes and checksum. After
// [media.PacketEncoder.Flush] it has the final values, which a container with
// random access can write back.
package flac
