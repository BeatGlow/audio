// Package audio decodes encoded audio and mixes typed planar PCM.
//
// Open encoded audio with [NewDecoder]. Import the formats the application
// uses, or import [github.com/BeatGlow/audio/codec/all] and
// [github.com/BeatGlow/audio/tracker/all] for the built-in file and tracker
// formats. Read from the decoder as a [Source] or pass it to [NewMixer].
// Use [Decoder.NextBlock] for a borrowed block when you can consume its
// data before the next read, seek or close.
//
// Use [NewRawSource] and [NewRawSink] for interleaved raw PCM with a known
// format. [NewReader] and [NewWriter] handle individual sample words for
// sample-level code such as [github.com/BeatGlow/audio/filter].
//
// Pass a non-nil context to public operations. Use context.Background when
// no parent context is available. A nil context returns [ErrNilContext].
//
// # Playback
//
// Open the sink and read its PCMFormat. Use [ResampleSource], [MapChannels]
// and [ConvertSource] when the rate, layout or encoding differs. The caller
// owns both endpoints and drains and closes a device when playback finishes.
// Context-aware endpoints can interrupt pending I/O. With ordinary I/O,
// cancel the transport or close the caller-owned pipe when needed.
//
// # File inspection and live PCM
//
// See [github.com/BeatGlow/audio/codec] for header and tag inspection,
// [github.com/BeatGlow/audio/waveform] for file and live peak previews and
// [History] for bounded planar PCM windows.
package audio
