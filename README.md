# BeatGlow Audio

Go 1.27.3 or later. The module builds with `CGO_ENABLED=0`.

- `audio.Reader[T]` and `audio.Writer[T]` read and write raw PCM using the selected sample type and byte order.
- `github.com/BeatGlow/audio/waveform` produces stereo peak previews from
  decoded files, CUE tracks, and live stereo PCM.
- `dsp` provides stereo spectrum analysis, decimation, and RMS power. The `purego` build tag selects scalar DSP and codec kernels.

## Decoding files and tracker modules

Import the formats you use. Import `github.com/BeatGlow/audio/codec/all` for
all built-in file codecs and `github.com/BeatGlow/audio/tracker/all` for all
tracker modules. Individual packages such as `codec/wave` and `tracker/mod`
register their own formats.

Applications can register custom codecs with `audio.RegisterFormat` or
`audio.RegisterFormatProbe`. Use `tracker.RegisterFormat` to register a module
loader and replay implementation.
The format can supply metadata from its parsed module, with the song name
mapped to the decoder's metadata title.

```go
decoder, err := audio.NewDecoderContext[float32](ctx, input, nil, audio.WithBlockConversion())
```

Use `audio.NewDecoder` when you do not need a context. The nil block lets the
decoder manage its sample planes. Supply an `audio.Block[T]` to reuse your own
storage. Each plane must have the same nonzero length, and the plane count must
match the decoded layout. `audio.WithBlockConversion()` permits a different
sample encoding. `audio.WithResampling()` permits a different sample rate
requested with `audio.WithSampleRate(rate)`.

## Waveform previews

Use `waveform.WaveForm(ctx, reader, size, waveform.Options{})` for a file.
Use `waveform.WaveFormCUE` for one track or `waveform.WaveFormsCUE` for
every audio track in a sheet. Both use the `INDEX 01` ranges of the referenced
FLAC files. The decoder uses the formats the application registers.

The default file or CUE waveform has 2,048 stereo peaks at the decoded sample
rate. Set `Options.Points` to change the peak count and `Options.SampleRate` to
resample before measuring. Mono appears on both sides. Surround channels are
mixed into stereo by speaker position, with LFE omitted.

Feed `audio.StreamBatch` values to `waveform.StreamWaveForm` for live previews.
The zero value expects 48 kHz stereo PCM and retains 320 peaks at 40 peaks per
second. Use `waveform.NewStreamWaveForm` to set the incoming PCM rate, peak rate,
or retained peak count.

## Sources, sinks, and mixing

`audio.Source[T]` and `audio.Sink[T]` exchange planar PCM and report counts in
frames. The `audio.Format` returned by `PCMFormat()` specifies the rate, ordered channel layout, and
encoding. The Go type describes storage. For example, signed 24-bit PCM uses
right-justified values in `int32`.

Use `audio.MonoLayout` or `audio.StereoLayout` when constructing a PCM format
with a known channel order.

```go
format := audio.Format{
    RateHz:   48000,
    Layout:   audio.StereoLayout,
    Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
}
```

Treat the shared layouts as read-only. Call `format.Clone()` before editing
its channel order.

`audio.NewMixer(sink, sources...)` checks that each source matches the sink's
format, then mixes with reusable buffers in `Run(ctx)`. The sink can suggest a
block size. Short I/O is handled in frames, and an exhausted source becomes
silent while the other sources continue. A canceled run returns the context
error even if its final read reports EOF. Live sources and sinks can implement
`audio.ContextSource` and `audio.ContextSink` so cancellation interrupts pending
I/O. For plain sources and sinks, the caller must unblock any pending I/O.

- `audio.NewRawSource`, `audio.NewRawReadSeeker`, and `audio.NewRawSink` handle
  interleaved raw PCM.
- `synth.NewTone` generates mono PCM and supports phase-aligned time seeks.
  `synth.Sine[T]` creates voices that can start, change pitch, and stop on
  scheduled output frames.
- `synth.LoadPCMInstrument` decodes a clip from an audio file. Set its root
  frequency and any envelopes or loops when loading it.
- `synth.NewSequencer` plays overlapping tracks of notes and rests for a
  fixed duration. Give the score enough time for any release tails.
- `tracker.NewReplayPlayer` plays a tick-based replay with scheduled synth
  voices, tempo changes, and order and row transitions. Its player implements
  `audio.Source[T]`, `audio.TimeSeeker`, and `audio.BlockSizeHint`. Forward seeks
  advance the current replay. Backward seeks rebuild replay state from the start.
- `tracker/mod`, `tracker/xm`, `tracker/s3m`, and `tracker/it` load native
  tracker modules and build typed PCM replays. See the
  [module replay demo](internal/test/tracker/module-replay/README.md) for
  playback profiles and examples.
- `tracker.NewSong` and `tracker.NewSongPlayer` edit patterns and play an
  independent snapshot. `synth.FM[T]` provides a two-operator instrument
  with scheduled controls and optional envelopes.
- `audio.NewDecoder` pulls typed decoder blocks. `audio.SourceFromDecoder` bridges
  them to a typed source at the decoded rate and channel layout.
- `driver.OpenPlayback` opens a float32 sink on the default output using
  CoreAudio on macOS or ALSA on Linux AMD64 and ARM64.
- On Linux, `alsa.OpenPlayback[int16]` and `alsa.OpenPlayback[float32]` open typed
  playback streams. Build the sources with the opened sink's negotiated format.
  Use `alsa.Card.Devices` for playback and capture discovery. For playback,
  read the negotiated format with `PCMFormat()` on the opened sink.
- On macOS, `coreaudio.OpenPlayback` takes a mono or stereo float32 PCM format
  and queues it to the default output device.

Drain a hardware sink to play its pending frames, then close it to release the
device. Codec inputs and raw stream readers and writers remain caller-owned.

### Matching an opened sink

Read the negotiated format from `sink.PCMFormat()`, then adapt each source
before constructing the mixer. `audio.ResampleSource` changes the sample rate,
`audio.MapChannels` applies a gain matrix, and `audio.ConvertSource` changes the
sample type and encoding. Keep the signal in floating-point PCM through
resampling and channel mixing if you want to quantize to integer PCM once.

The following function takes a mono float32 source and a negotiated stereo
int16 sink. The two rows of the matrix each copy the mono input to one output
plane in the sink's channel order.

```go
func playMono(ctx context.Context, sink audio.Sink[int16], source audio.Source[float32]) error {
    target := sink.PCMFormat()
    rated, err := audio.ResampleSource(source, target.RateHz)
    if err != nil {
        return err
    }
    stereo, err := audio.MapChannels(rated, target.Layout, [][]float64{{1}, {1}})
    if err != nil {
        return err
    }
    converted, err := audio.ConvertSource[int16](stereo, target.Encoding)
    if err != nil {
        return err
    }
    mixer, err := audio.NewMixer(sink, converted)
    if err != nil {
        return err
    }
    return mixer.Run(ctx)
}
```

Pass an explicit matrix for surround downmixing. For a packed 24-bit raw PCM
sink, use `int32` and signed 24-bit encoding. Rate conversion uses a causal filter
with startup delay, preserves the source's advertised media duration, and
supports sequential reads. At equal rates the original source also retains any
seek support.

## Raw PCM example

```go
package main

import (
    "encoding/binary"
    "io"
    "os"

    "github.com/BeatGlow/audio"
)

func main() {
    f, err := os.Open("/tmp/mpd.fifo")
    if err != nil {
        panic(err)
    }
    defer func() { _ = f.Close() }()

    // Allocate a buffer of 1024 float64 samples.
    samples := make(audio.Samples[float64], 1024)

    r := audio.NewReader[float64](f, binary.BigEndian)
    for {
        n, err := r.ReadSamples(samples)
        if n > 0 {
            println("Read", n, "samples")
        }
        if err == io.EOF {
            break
        } else if err != nil {
            panic(err)
        }
    }
}
```

## Development checks

Install [pre-commit](https://pre-commit.com/) and run the following from the checkout:

```sh
CGO_ENABLED=0 go install golang.org/x/tools/cmd/goimports@v0.52.0
pre-commit install
CGO_ENABLED=0 GOTOOLCHAIN=local pre-commit run --all-files
```

Keep the Go binary directory on `PATH` so the hooks can find `goimports`.
Pre-commit installs the pinned Go, Markdown, and YAML hook environments. Forgejo Actions runs the same
hooks on pull requests and pushes to `dev` and `main`, then tests scalar fallbacks and
cross-builds for Linux and macOS.

The race hook runs `go test -race` on macOS ARM64 with CGO disabled. Go 1.27
requires CGO for race instrumentation on the Linux runner, so Linux repeats
the tap concurrency tests with CGO disabled.

Use `dev` as the base for development branches and approved pull requests.
