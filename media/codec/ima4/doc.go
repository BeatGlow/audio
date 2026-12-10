// Package ima4 decodes and encodes Apple IMA4 ADPCM.
//
// A channel packet is 34 bytes and holds 64 frames. A group is one channel
// packet per channel in plane order, and a media packet holds one or more whole
// groups. [media.Stream.Config] is empty. PCM is signed 16-bit as [audio.Buffer]
// of int32.
//
// An encoder packet holds 64 groups (4096 frames), except the last, which is
// padded with zero PCM. The final [media.Packet.Duration] includes the padding
// and [media.Packet.TrimEnd] counts it. After [media.PacketEncoder.Flush],
// [media.Stream.Frames] is the number of frames written.
package ima4
