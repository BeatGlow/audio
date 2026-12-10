// Package truehd decodes Dolby TrueHD.
//
// [media.Stream.Config] is empty. A packet is one access unit with its length
// word and input timing, but without the timestamp header of a standalone
// stream. The first packet a decoder sees, and the first one after
// [media.PacketDecoder.Reset], must carry a major sync. A later major sync is a
// restart point and must keep the rate and channel layout.
//
// [media.Stream.TimeBase] is the sampling rate, and a packet lasts the access
// unit's samples: 40, 80 or 160 at 48, 96 or 192 kHz, and the same at the 44.1
// kHz family. The decoder trims a short last access unit and does not pad.
//
// No configuration carries the channel layout, so the decoder takes it from
// [media.Stream.Format] and checks it against the first packet it decodes. A
// container fills it in from the first access unit. For a stream with object
// substreams the layout is that of the channel-based presentation. Output is
// 24-bit signed PCM in [audio.Buffer] of int32, borrowed until the next Decode
// call. The encoding in Format is ignored.
//
// Streams the decoder cannot handle (MLP (FBB) syncs, unknown sample rate codes,
// presentations with no known layout, block-level error protection, a change of
// format inside a stream) return errors that match [media.ErrUnsupported].
// Damaged access units return other errors. Any decode error is terminal until
// Reset, because later access units depend on the predictor state.
package truehd
