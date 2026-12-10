// Package audio defines typed planar PCM and the parts that move it between
// decoders, effects, mixers and devices.
//
// # PCM
//
// A [Buffer] holds one plane per channel, and every count is in frames. A
// [Format] gives the rate, the channel [Layout] in plane order, and the
// [Encoding]: signed, unsigned or floating-point PCM, with integer samples
// right-justified at their valid bit depth. The Go sample type is the
// storage, so 24-bit PCM uses int32 with [Encoding.Bits] set to 24.
// [ValidateFormat] lists the combinations a stream may use.
//
// [FrameAt] and [TimeAtFrame] convert between frames and time at a given rate.
//
// # Sources and sinks
//
// A [Source] fills caller-owned planes with [Source.ReadFrames] and reports [io.EOF] at
// the end, possibly together with the last frames. A [Sink] takes planes with
// [Sink.WriteFrames]. Handle the frames a call returns before its error.
//
// Endpoints can add optional interfaces:
//
//   - [ContextSource] and [ContextSink] let a pending read or write stop when
//     its context is canceled.
//   - [FrameSeeker], [FrameCounter] and [DurationSource] report seeking and
//     length.
//   - [BlockSizeHint] gives the block size a sink prefers.
//
// Public operations take a non-nil context and return [ErrNilContext] for
// nil. Use [context.Background] when there is no parent context.
//
// # Files and streams
//
// [github.com/BeatGlow/audio/media] reads encoded audio and tracker modules
// as a [Source] and writes them as a [Sink]. Import the formats the
// application uses, or the bundles
// [github.com/BeatGlow/audio/media/container/all],
// [github.com/BeatGlow/audio/media/codec/all] and
// [github.com/BeatGlow/audio/media/sequencer/all]. A media reader also offers
// [github.com/BeatGlow/audio/media.Reader.NextBlock], which lends its own planes until the next read, seek or close.
//
// [NewRawSource] and [NewRawSink] carry interleaved raw PCM in a known
// format. [Interleave], [Deinterleave] and [Samples] handle sample words
// without a channel layout.
//
// # Conversion
//
// Adapters wrap a source and return it unchanged when there is nothing to do:
//
//   - [ConvertSource] changes the sample type and encoding.
//   - [ResampleSource] changes the rate.
//   - [ConvertLayout] mixes to another layout with the AC-3 downmix of
//     ETSI TS 102 366 clause 6.8, or reorders the same channels.
//     [LayoutGains] returns its matrix, and [CanConvertLayout] reports
//     whether a pair of layouts is supported.
//   - [MapChannels] applies any gain matrix.
//
// [ConvertBlock] converts one block between encodings.
//
// # Channel layouts
//
// A [Layout] lists a [Channel] per plane. [MonoLayout], [StereoLayout],
// [StereoSubwooferLayout], [Surround51Layout] and [Surround71Layout] are the
// common ones. [LayoutFromMask] and [MaskFromLayout] convert WAVE speaker
// masks.
//
// # Mixing and playback
//
// [NewMixer] sums sources of one format into a sink, and [Mixer.Run] pumps
// them until they end. The caller drains and closes the sink afterwards.
// [BufferFor] allocates planes sized for a sink, for callers that move PCM in
// their own loop.
//
// [github.com/BeatGlow/audio/driver] opens playback devices and connects a
// source to one, converting only what the device does not accept.
//
// # History and previews
//
// [History] keeps a bounded window of recent PCM for concurrent readers, such
// as a live waveform. [github.com/BeatGlow/audio/waveform] builds peak
// previews of files and live PCM.
package audio
