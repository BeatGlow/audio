# BeatGlow Audio

Go 1.27.3 or later. The module builds with `CGO_ENABLED=0`. See the
[v1 compatibility guide](docs/compatibility.md) for supported targets and
changes from v0.1.0.

- `audio.Reader[T]` and `audio.Writer[T]` read and write raw PCM using the selected sample type and byte order.
- `audio.WaveForm` produces stereo peak envelopes from supported audio files,
  including 5.1 AAC-LC in MP4. See [audio codecs](codec/README.md) for native decoder contracts.
- `audio.WaveFormCUE` produces a stereo waveform for an individual CUE track
  using the `INDEX 01` range in its referenced FLAC file. Use
  `audio.WaveFormsCUE` to produce every track waveform in a sheet with
  one forward scan per referenced FILE group.
- `dsp` provides stereo spectrum analysis, decimation, and RMS power. The `purego` build tag selects scalar DSP and codec kernels.

## Sources, sinks, and mixing

`audio.Source[T]` and `audio.Sink[T]` exchange planar PCM and report counts in
frames. Their `PCMFormat` specifies the rate, ordered channel layout, and
encoding. The Go type describes storage. For example, signed 24-bit PCM uses
right-justified values in `int32`.

`audio.NewMixer(sink, sources...)` checks that each source matches the sink's
format, then mixes with reusable buffers in `Run(ctx)`. The sink can suggest a
block size. Short I/O is handled in frames, and an exhausted source becomes
silent while the other sources continue. A canceled run returns the context
error even if its final read reports EOF. Live sources and sinks can implement
`audio.ContextSource` and `audio.ContextSink` so cancellation interrupts pending
I/O. For plain sources and sinks, the caller must unblock any pending I/O.

- `pcm.NewRawSource`, `pcm.NewRawReadSeeker`, and `pcm.NewRawSink` handle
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
- `codec.OpenBlocks` pulls native decoder blocks. `pcm.SourceFromDecoder` bridges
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
before constructing the mixer. `pcm.ResampleSource` changes the sample rate,
`pcm.MapChannels` applies a gain matrix, and `pcm.ConvertSource` changes the
sample type and encoding. Keep the signal in floating-point PCM through
resampling and channel mixing if you want to quantize to integer PCM once.

The following function takes a mono float32 source and a negotiated stereo
int16 sink. The two rows of the matrix each copy the mono input to one output
plane in the sink's channel order.

```go
func playMono(ctx context.Context, sink audio.Sink[int16], source audio.Source[float32]) error {
    target := sink.PCMFormat()
    rated, err := pcm.ResampleSource(source, target.RateHz)
    if err != nil {
        return err
    }
    stereo, err := pcm.MapChannels(rated, target.Layout, [][]float64{{1}, {1}})
    if err != nil {
        return err
    }
    converted, err := pcm.ConvertSource[int16](stereo, target.Encoding)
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
cross-builds for Linux and macOS. CI uses Go 1.27.4 and also runs a vulnerability
scan and a Linux race job with CGO enabled for instrumentation.

The local race hook runs `go test -race` with CGO disabled on macOS ARM64.
On other targets it repeats the suite with one and four scheduler threads.

Use `dev` as the base for development branches and approved pull requests.
See the [release runbook](docs/releasing.md) for candidate and release checks.
