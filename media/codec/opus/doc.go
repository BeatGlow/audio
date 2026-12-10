// Package opus decodes and encodes Opus.
//
// [media.Stream.Config] is the Opus identification header ("OpusHead", RFC 7845
// section 5.1), so one codec serves Ogg, MP4 and Matroska. A packet is one Opus
// packet or, for mapping family 1, the self-delimited packets of all coded
// streams in one. [media.Stream.TimeBase] is [RateHz], and
// [media.Stream.PreSkip] is the pre-skip of the header or the container's own
// delay.
//
// The decoder emits [audio.Buffer] of float32 at 48 kHz and applies the output
// gain of the header. It does not trim: the caller drops the pre-skip and
// padding that [media.Packet] and [media.Stream] state. A decode error is
// terminal until [media.PacketDecoder.Reset]. Decoding starts cleanly at a seek
// target after [SeekPreRoll] ticks (160 ms) of pre-roll, which [media.PreRoller]
// reports. The 80 ms seek pre-roll some containers declare is too short for the
// long CELT and SILK windows.
//
// The encoder takes [audio.Buffer] of float32 with 1 to 8 channels at 8, 12, 16,
// 24 or 48 kHz, in any plane order that holds the speakers of the Opus layout
// for the channel count. It uses the automatic bitrate and 20 ms packets. Packet
// times are ticks of 48 kHz whatever the input rate. [media.Stream.PreSkip]
// holds the lookahead, so presented time is PTS minus PreSkip.
// [media.Packet.End] is the Ogg granule position, which counts the pre-skip, and
// the last packet's [media.Packet.TrimEnd] drops the padding after the input.
// After [media.PacketEncoder.Flush], [media.Stream.Frames] is the presented
// length in ticks.
package opus
