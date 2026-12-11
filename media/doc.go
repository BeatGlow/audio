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
// # Probe cost
//
// [Probe] opens the container and reads no packets. On a seekable input it
// reads the first 64 KiB once and serves the signature checks of every
// container from it, then reads what the matching container needs to
// describe the streams. [WithReadLimit] caps the bytes read,
// [WithMetadataMode] with [MetadataTextOnly] skips artwork, and
// [WithoutFullScan] keeps the reader from reading the whole input for a
// length or a seek point. On a forward-only input [ProbeReader] hands back
// the bytes it consumed. Each container package documents the ranges it
// reads. In short:
//
//   - Constant cost: AAC (ADTS), AC-3, DSF, DTS, TrueHD and WavPack read
//     their head; SACD reads its table of contents sectors; MP3 reads its
//     head and the last 512 bytes. Audio CD reads the disc's table of
//     contents or the cue sheet.
//   - Cost that grows with the metadata: AIFF, APE, ASF, CAF, DSDIFF, FLAC,
//     ID3, Ogg, TTA and WAVE walk chunk or block headers and read their
//     tags. Artwork is read only by APE, TTA and Ogg, in every mode.
//   - Cost that grows with the file: MP4 reads its sample tables, and every
//     fragment header of a fragmented file; Matroska visits each cluster
//     header; CAF reads the packet table of variable packet formats; FLAC
//     and TTA read their seek tables.
//   - A sequencer loads the whole module.
//
// Before any container probes, input containers inspect the caller's handle
// directly: SACD reads three 8-byte signatures of a seekable input there,
// outside the read limit and the shared head read.
//
// A length that takes a full scan, such as an Ogg file's last granule
// position or the frame count of a variable bitrate MP3 file without a tag,
// is left to [StreamLengther] and the Reader, and Probe reports [NoTime].
//
// See docs/design.md in the repository for the rules behind these contracts.
package media
