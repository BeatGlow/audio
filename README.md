# BeatGlow Audio

Go 1.27.3 or later. The module builds with `CGO_ENABLED=0`.

- `audio.Reader[T]` and `audio.Writer[T]` read and write raw PCM using the selected sample type and byte order.
- `audio.WaveForm` produces stereo peak envelopes from supported audio files. See [audio codecs](codec/README.md) for native decoder contracts.
- `dsp` provides stereo spectrum analysis, decimation, and RMS power. The `purego` build tag selects scalar DSP and codec kernels.

Live PCM capture via `audio.OpenTap` requires `libasound.so.2` and an ALSA capture PCM named `tap` on Linux AMD64 or ARM64. Configure it for stereo S32_LE at 48 kHz.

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
