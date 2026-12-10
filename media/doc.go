// Package media reads and writes encoded audio.
//
// [NewReader] identifies a file or stream, opens the matching container, codec or
// sequencer, and returns a [Reader], an [audio.Source] of the requested sample type.
// [Probe] describes the streams of an input without decoding it. [NewWriter]
// encodes PCM through a [MuxContainer] and an [EncodeCodec].
//
// A [Container] finds streams in a file and yields their packets. A [Codec] turns
// packets into PCM and back. A [Mapping] tells a container which codec a stream
// uses, so a codec can enter an existing container without changing it. A
// [Sequencer] loads a module and renders it.
//
// Format packages register themselves on import. Import the formats the
// application uses, or [github.com/BeatGlow/audio/media/all] for every built-in
// format:
//
//	import _ "github.com/BeatGlow/audio/media/all"
//
//	r, err := media.NewReader[int32](ctx, file)
//	if err != nil {
//		return err
//	}
//	defer r.Close()
//
// See docs/design.md in the repository for the rules behind these contracts.
package media
