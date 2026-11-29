// Package audio decodes audio into PCM, reads and writes PCM, and mixes
// sources for playback.
//
// Use [NewReader] or [NewWriter] when the input or output is raw PCM and you
// already know its sample type and byte order. These exchange samples. To
// exchange planar PCM with a sample rate and channel layout, use the raw
// adapters [NewRawSource] and [NewRawSink].
//
// Use [NewDecoder] or [NewDecoderContext] for encoded audio. Import the formats
// the application uses. The packages [github.com/BeatGlow/audio/codec/all] and
// [github.com/BeatGlow/audio/tracker/all] register all built-in formats.
// Each returned block borrows the decoder's channel planes. Read or copy them
// before advancing, seeking, or closing the decoder. SourceFromDecoder
// bridges the decoder to a typed Source. The [github.com/BeatGlow/audio/waveform]
// package builds stereo peak previews from files, CUE tracks, and live PCM.
//
// # Playing through a negotiated sink
//
// Open the sink first and read its Format. For example, to play a mono
// float32 source on a negotiated stereo int16 sink, call ResampleSource
// with the sink rate, MapChannels with the sink layout and the matrix
// [][]float64{{1}, {1}}, then ConvertSource[int16] with the sink encoding.
// Pass the converted source and the sink to [NewMixer]. A Sink may accept a
// short write and may access the channel planes only during that call.
//
// For live playback, use ContextSource and ContextSink for pending I/O
// that must stop on cancellation. The rate, layout, and encoding adapters
// carry through a source's context-aware reads. When an endpoint uses plain Source or
// Sink methods, the caller must arrange to unblock the transport. For
// example, open a hardware sink with the same cancellable context passed to
// the mixer, or close a caller-owned pipe on cancellation. Drain a playback
// sink when you want already accepted frames to finish playing.
//
// # Analyzing live PCM
//
// Use [History] for typed planar sample windows in any fixed PCM layout.
// The [StreamBatch] example shows how to track dropped frames and restart capture.
package audio
