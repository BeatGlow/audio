// Package audio reads and writes PCM, mixes sources for playback, and generates
// waveform previews from audio files.
//
// Use [NewReader] or [NewWriter] when the input or output is raw PCM and you
// already know its sample type and byte order. These exchange samples. To
// exchange planar PCM with a sample rate and channel layout, use the raw
// adapters in [github.com/BeatGlow/audio/pcm].
//
// Use codec.Open in [github.com/BeatGlow/audio/codec] for encoded audio.
// Each returned block borrows the decoder's channel planes. Read or copy them
// before advancing, seeking, or closing the decoder. pcm.SourceFromDecoder
// bridges the decoder to a typed pcm.Source. For a stereo peak preview, use
// [WaveForm] on a seekable file or [WaveFormCUE] for a track in a CUE sheet.
//
// # Playing through a negotiated sink
//
// Open the sink first and read its pcm.Format. For example, to play a mono
// float32 source on a negotiated stereo int16 sink, call pcm.ResampleSource
// with the sink rate, pcm.MapChannels with the sink layout and the matrix
// [][]float64{{1}, {1}}, then pcm.ConvertSource[int16] with the sink encoding.
// Pass the converted source and the sink to [NewMixer]. A pcm.Sink may accept a
// short write and may access the channel planes only during that call.
//
// For live playback, use pcm.ContextSource and pcm.ContextSink for pending I/O
// that must stop on cancellation. The rate, layout, and encoding adapters
// carry through a source's context-aware reads. When an endpoint uses plain pcm.Source or
// pcm.Sink methods, the caller must arrange to unblock the transport. For
// example, open a hardware sink with the same cancellable context passed to
// the mixer, or close a caller-owned pipe on cancellation. Drain a playback
// sink when you want already accepted frames to finish playing.
//
// # Analyzing live PCM
//
// Feed caller-owned 48 kHz stereo PCM to [StreamWaveForm] for peak points and
// to [History] for sample windows. The runnable [StreamBatch] example shows
// how to keep the capture frame count across drops and reset it on restart.
package audio
