// Package dts decodes DTS Core and DTS-HD Master Audio.
//
// [media.Stream.Config] is empty. A packet is one DTS access unit: a Core frame
// with the extension substream that follows it, if any, or an extension
// substream alone. [media.Stream.TimeBase] is the sampling rate, and a packet
// lasts the samples its frame declares. The decoder does not trim.
//
// The decoder reconstructs the lossless XLL extension when the stream has one,
// and the Core otherwise. No configuration carries the output format, so it
// comes from [media.Stream.Format]: the rate, the speaker layout and the
// encoding (float32 for Core, signed integer at the asset's precision for XLL).
// A container fills it in from the first packet, for which [FormatOf] gives the
// same answer as the decoder, and the decoder checks the first packet it decodes
// against it. It emits [audio.Buffer] of float32 for Core and of int32 for XLL,
// borrowed until the next Decode call. A packet it cannot handle returns an
// unsupported-format error.
//
// Decoding starts at a Core frame or an XLL frame with a synchronization point,
// which the container marks [media.Packet.Sync]. After a seek,
// [media.PacketDecoder.Reset] drops the filter state and the next packet
// restarts the stream, with [PreRoll] ticks of pre-roll to rebuild it.
package dts
