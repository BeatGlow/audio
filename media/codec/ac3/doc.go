// Package ac3 decodes AC-3 and E-AC-3.
//
// [media.Stream.Config] is empty. A packet is one syncframe with its CRC words.
// For E-AC-3 it is one independent syncframe with its dependent substreams.
// [media.Stream.TimeBase] is the sampling rate, and a packet lasts as many ticks
// as its independent syncframe holds blocks of 256 samples (1536 for AC-3). The
// decoder does not trim or pad.
//
// No configuration carries the channel layout, so the decoder takes it from
// [media.Stream.Format] and checks it against the first packet it decodes. A
// container fills it in from the first packet. The encoding in Format is
// ignored. The decoder emits [audio.Buffer] of float32, borrowed until the next
// Decode call.
//
// Streams the decoder cannot handle (bsid 9 and 10, additional E-AC-3
// substreams, a change of rate or channel layout inside a stream) return errors
// that match [media.ErrUnsupported]. A decode error is terminal until
// [media.PacketDecoder.Reset].
package ac3
