// Package sequencer renders sequenced modules, such as tracker modules, to PCM.
//
// It holds the [Player], the [Song] and voice model, the [Replay] interface that
// each format implements, the authored-song API, and [New], which turns a format's
// probe, load, replay and metadata functions into a [github.com/BeatGlow/audio/media.Sequencer].
//
// A sequencer renders a module instead of decoding it. A module loaded through
// [New] renders stereo signed 16-bit PCM in int32 at the requested rate, or at
// [DefaultRateHz] when the rate is zero or the replay cannot run at it, and
// the render stops at the first return to a visited order position. Other
// sequencers set their own output: MIDI renders signed 32-bit PCM in int32 and
// 32-bit float PCM. Sources seek by frame. Loading and rendering stop when the
// context is canceled, and errors carry the format name.
package sequencer
