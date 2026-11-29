# BeatGlow Audio

BeatGlow Audio is a Go library for decoding audio files and tracker modules,
mixing and playing PCM, and analyzing audio. It requires Go 1.27.3 or later
and builds with `CGO_ENABLED=0`.

```sh
go get github.com/BeatGlow/audio
```

[Package reference](https://pkg.go.dev/github.com/BeatGlow/audio)

| Task | Go documentation |
| --- | --- |
| Decode files and tracker modules | [`audio.NewDecoder`](https://pkg.go.dev/github.com/BeatGlow/audio#NewDecoder) |
| Read tags and inspect encoded formats | [`codec`](https://pkg.go.dev/github.com/BeatGlow/audio/codec) |
| Generate file, CUE, and live waveforms | [`waveform`](https://pkg.go.dev/github.com/BeatGlow/audio/waveform) |
| Mix and play PCM | [`audio.NewMixer`](https://pkg.go.dev/github.com/BeatGlow/audio#NewMixer) and [`driver.OpenPlayback`](https://pkg.go.dev/github.com/BeatGlow/audio/driver#OpenPlayback) |
| Analyze samples and resample PCM | [`dsp`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp) |
| Create and play synthesized or tracker audio | [`synth`](https://pkg.go.dev/github.com/BeatGlow/audio/synth) and [`tracker`](https://pkg.go.dev/github.com/BeatGlow/audio/tracker) |

Import the format packages you use. The `codec/all` and `tracker/all`
registration bundles enable the built-in formats.

## PCM sample types

Choose `T` for the PCM your code reads or writes. For example,
`audio.NewDecoder[float32](ctx, input)` yields floating-point samples.
Read them into an `audio.Buffer[float32]` with one slice per channel.
The Go type describes storage. Use `PCMFormat()` to check the sample rate,
channel layout, and encoding.

A mixer needs sources and a sink with the same sample type and PCM format.
For an integer sink, use its sample type, such as `int16`, and adapt the source
with [`audio.ConvertSource`](https://pkg.go.dev/github.com/BeatGlow/audio#ConvertSource)
if the sample type or encoding differs.

## Examples

- [Mix a float32 decoder and tracker player](https://pkg.go.dev/github.com/BeatGlow/audio#example-Mixer-Float32Playback)
  shows how to read a PCM buffer and mix two sources.
- [Play three chords with an int16 synth](https://pkg.go.dev/github.com/BeatGlow/audio/synth#example-NewSequencer-ThreeChords)
  builds a score with three simultaneous sine voices.
