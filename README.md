# BeatGlow Audio

Go 1.27.3 or later. The module builds with `CGO_ENABLED=0`.

- `audio.Reader[T]` and `audio.Writer[T]` read and write raw PCM using the selected sample type and byte order.
- `audio.WaveForm` produces stereo peak envelopes from supported audio files. See [audio codecs](codec/README.md) for native decoder contracts.
- `dsp` provides stereo spectrum analysis, decimation, and RMS power. The `purego` build tag selects scalar DSP and codec kernels.

Live PCM capture via `audio.OpenTap` requires `libasound.so.2` and an ALSA capture PCM named `tap` on Linux AMD64 or ARM64. Configure it for stereo S32_LE at 48 kHz.

## Sources, sinks, and mixing

`audio.Source[T]` and `audio.Sink[T]` exchange planar PCM and report counts in
frames. Their `PCMFormat` specifies the rate, ordered channel layout, and
encoding. The Go type describes storage. For example, signed 24-bit PCM uses
right-justified values in `int32`.

`audio.NewMixer(sink, sources...)` checks that each source matches the sink's
format, then mixes with reusable buffers in `Run(ctx)`. The sink can suggest a
block size. Short I/O is handled in frames, and an exhausted source becomes
silent while the other sources continue.

- `pcm.NewRawSource`, `pcm.NewRawReadSeeker`, and `pcm.NewRawSink` handle
  interleaved raw PCM.
- `synth.NewTone` generates mono PCM and supports phase-aligned time seeks.
- `codec.OpenBlocks` pulls native decoder blocks. `pcm.SourceFromDecoder` bridges
  them to a typed source at the decoded rate and channel layout.
- On Linux, `alsa.OpenPlayback[int16]` and `alsa.OpenPlayback[float32]` open typed
  playback streams. Build the sources with the opened sink's negotiated format.
- On macOS, `coreaudio.OpenPlayback` takes a mono or stereo float32 PCM format
  and queues it to the default output device.

Drain a hardware sink to play its pending frames, then close it to release the
device. Codec inputs and raw stream readers and writers remain caller-owned.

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
CGO_ENABLED=0 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
pre-commit install
pre-commit run --all-files
```

Keep the Go binary directory on `PATH` so the hooks can find both tools.
Pre-commit sets up the Markdown and YAML linters. Forgejo Actions runs the same
hooks on pull requests and pushes to `dev` and `main`, then tests scalar fallbacks and
cross-builds for Linux and macOS.

The race hook runs `go test -race` on macOS ARM64 with CGO disabled. Go 1.27
requires CGO for race instrumentation on the Linux runner, so Linux repeats
the tap concurrency tests with CGO disabled.

Use `dev` as the base for development branches and approved pull requests.
