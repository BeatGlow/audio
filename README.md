# BeatGlow Audio

Go 1.27.3 or later. The module builds with `CGO_ENABLED=0`.

Decode a file with [audio.NewDecoder](example_test.go) or build its peaks with
[waveform.WaveForm](waveform/example_test.go). See the
[v1 compatibility guide](docs/compatibility.md) for supported targets, contracts,
and migration notes.

## Decoding files and tracker modules

Import the formats the application uses. Use the registration-only imports
`github.com/BeatGlow/audio/codec/all` for file codecs and
`github.com/BeatGlow/audio/tracker/all` for tracker modules. Applications can
register their own formats with `audio.RegisterFormat`,
`audio.RegisterFormatProbe`, or `tracker.RegisterFormat`.

```go
decoder, err := audio.NewDecoder[float32](ctx, input)
```

The decoder is an `audio.Source[float32]`. Pass it to the mixer, or call
`ReadFrames` with an `audio.Buffer[float32]` for caller-owned planes. Call
`NextBlock` to borrow one block until the next read, seek, or close.
`audio.WithSampleRate(rate)` asks for output at a specific rate. When the
format cannot render directly at that rate, the decoder resamples.

## Reading metadata

Use `codec.ReadMetadata(ctx, readerAt, size)` for file tags and artwork. It
returns a `tag.Metadata` snapshot and leaves the input position unchanged.
If you already have a decoder, use `decoder.Metadata()` and drain updates
with `decoder.TakeMetadataUpdates()`. See the [metadata guide](codec/README.md#encoded-format-and-metadata)
for artwork ownership and supported formats.

## Waveform previews

Use `waveform.WaveForm(ctx, readerAt, size, waveform.Options{})` for a file.
Use `waveform.WaveFormCUE` for one track or `waveform.WaveFormsCUE` for
every audio track in a sheet. Both use the `INDEX 01` ranges of the referenced
FLAC files. The decoder uses the formats the application registers.

The default file or CUE waveform returns 2,048 chronological left/right peak
pairs in `[0, 1]` at the native sample rate. Set `Options.Points` to change the peak count and `Options.SampleRate` to
resample before measuring. Mono appears on both sides. Surround channels are
mixed into stereo by speaker position, with LFE omitted.

For live previews, pass a `waveform.StreamBatch` to `StreamWaveForm.AddBatch`.
The batch carries normalized left and right PCM planes and their position in
the capture stream. The same planes can feed history, as shown in the
[live waveform example](waveform/stream_example_test.go).
The zero value expects 48 kHz stereo PCM and retains 320 peaks at 40 peaks per
second. Use `waveform.NewStreamWaveForm` to set the incoming PCM rate, peak rate,
or retained peak count.

## Sources, sinks, and mixing

`audio.Source[T]` and `audio.Sink[T]` exchange planar PCM and report counts in
frames. The `audio.Format` returned by `PCMFormat()` specifies the rate, ordered channel layout, and
encoding. The Go type describes storage. For example, signed 24-bit PCM uses
right-justified values in `int32`.

For the encoded codec and native rate without PCM decoding, use
`codec.ReadSourceFormat`. The probe needs no format registration and inspects
from the input's current position.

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

[`audio.NewMixer(sink, sources...)`](example_test.go) checks that each source matches the sink's
format, then mixes with reusable buffers in `Run(ctx)`. The sink can suggest a
block size. Short I/O is handled in frames, and an exhausted source becomes
silent while the other sources continue. A canceled run returns the context
error even if its final read reports EOF. Live sources and sinks can implement
`audio.ContextSource` and `audio.ContextSink` so cancellation interrupts pending
I/O. For plain sources and sinks, the caller must unblock any pending I/O.

- `audio.NewRawSource` and `audio.NewRawSink` handle interleaved raw PCM. A
  seekable, frame-aligned source also implements `audio.FrameSeeker`.
- `synth.NewTone` generates mono PCM and supports phase-aligned time seeks.
  `synth.Sine[T]` creates voices that can start, change pitch, and stop on
  scheduled output frames.
- `synth.LoadPCMInstrument` decodes a clip from an audio file. Set its root
  frequency and any envelopes or loops when loading it.
- `synth.NewSequencer` plays overlapping tracks of notes and rests for a
  fixed duration. Give the score enough time for any release tails.
- `tracker.NewReplayPlayer` plays a tick-based replay with scheduled synth
  voices, tempo changes, and order and row transitions. Its player implements
  `audio.Source[T]`, `audio.FrameSeeker`, and `audio.BlockSizeHint`. Forward seeks
  advance the current replay. Backward seeks rebuild replay state from the start.
- The individual tracker packages load native modules and build typed PCM
  replays for MOD, XM, S3M, IT, STM and MTM. See the
  [module replay demo](internal/test/tracker/module-replay/README.md) for
  playback profiles and examples.
- `tracker.NewSong` and `tracker.NewSongPlayer` edit patterns and play an
  independent snapshot. `synth.FM[T]` provides a two-operator instrument
  with scheduled controls and optional envelopes.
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
with startup delay. It retains advertised media duration and exact frame
seeking when the source supplies those capabilities.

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
cross-builds for Linux and macOS. CI uses Go 1.27.4 and also runs a vulnerability
scan and a Linux race job with CGO enabled for instrumentation. On macOS ARM64,
the local hook runs race tests with CGO disabled.

Use `dev` as the base for development branches. See the [release runbook](docs/releasing.md) for candidate checks.
