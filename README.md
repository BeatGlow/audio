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

<!-- markdownlint-disable MD033 -->

### [Mix a float32 decoder and tracker player](https://pkg.go.dev/github.com/BeatGlow/audio#example-Mixer-Float32Playback)

<details>
<summary>Example code</summary>

```go
package main

import (
    "bytes"
    "context"
    "encoding/binary"
    "fmt"
    "os"

    "github.com/BeatGlow/audio"
    _ "github.com/BeatGlow/audio/codec/all"
    "github.com/BeatGlow/audio/tracker"
    "github.com/BeatGlow/audio/tracker/mod"
)

func main() {
    ctx := context.Background()

    // Decode an AAC file as float32 PCM. Keep the input open until decoding ends.
    input, err := os.Open("testdata/aac-lc-stereo-44100.m4a")
    if err != nil {
        panic(err)
    }
    defer func() { _ = input.Close() }()
    decoder, err := audio.NewDecoder[float32](ctx, input)
    if err != nil {
        panic(err)
    }
    defer func() { _ = decoder.Close() }()
    format := decoder.PCMFormat()

    // Load a MOD and render it at the decoder's rate and channel layout.
    moduleFile, err := os.Open("internal/test/tracker/module-replay/testdata/ode-to-joy.mod")
    if err != nil {
        panic(err)
    }
    defer func() { _ = moduleFile.Close() }()
    module, err := mod.Load(moduleFile)
    if err != nil {
        panic(err)
    }
    replay, config, err := mod.NewReplay[float32](module)
    if err != nil {
        panic(err)
    }
    player, err := tracker.NewReplayPlayer(format, replay, config)
    if err != nil {
        panic(err)
    }

    // A Buffer has one slice per channel. Only the first n frames of each
    // slice are valid after ReadFrames. Restart so the mixer starts at zero.
    const frames = 256
    preview := make(audio.Buffer[float32], len(format.Layout))
    for ch := range preview {
        preview[ch] = make([]float32, frames)
    }
    n, err := player.ReadFrames(preview)
    if err != nil {
        panic(err)
    }
    if err := player.Restart(); err != nil {
        panic(err)
    }

    // Write interleaved PCM to memory so this example runs without a device.
    // For playback, use driver.OpenPlayback as the sink. Open the device
    // first, adapt the decoder and build the player to match its PCMFormat,
    // then drain and close the device after the mix.
    var pcm bytes.Buffer
    sink, err := audio.NewRawSink[float32](&pcm, format, binary.LittleEndian)
    if err != nil {
        panic(err)
    }
    mixer, err := audio.NewMixer(sink, decoder, player)
    if err != nil {
        panic(err)
    }
    if err := mixer.Run(ctx); err != nil {
        panic(err)
    }

    fmt.Printf("%d Hz, %d channels, %d preview frames, wrote PCM: %t\n",
        format.RateHz, len(format.Layout), n, pcm.Len() > 0)
}
```

</details>

### [Play three chords with an int16 synth](https://pkg.go.dev/github.com/BeatGlow/audio/synth#example-NewSequencer-ThreeChords)

<details>
<summary>Example code</summary>

```go
package main

import (
    "bytes"
    "context"
    "encoding/binary"
    "fmt"
    "time"

    "github.com/BeatGlow/audio"
    "github.com/BeatGlow/audio/synth"
)

func main() {
    format := audio.Format{
        RateHz: 48000,
        Layout: audio.MonoLayout,
        Encoding: audio.Encoding{
            Kind: audio.SignedPCM,
            Bits: 16,
        },
    }
    const chordLength = 500 * time.Millisecond
    chords := [][3]float64{
        {261.63, 329.63, 392.00}, // C major: C4, E4, G4.
        {349.23, 440.00, 523.25}, // F major: F4, A4, C5.
        {392.00, 493.88, 587.33}, // G major: G4, B4, D5.
    }

    // Each track has one voice. Start all three tracks together so the
    // notes within each chord sound at the same time.
    var tracks [3]synth.Track[int16]
    for voice := range tracks {
        tracks[voice].Instrument = synth.Sine[int16]{}
        for _, chord := range chords {
            tracks[voice].Notes = append(tracks[voice].Notes, synth.Note{
                Duration:    chordLength,
                FrequencyHz: chord[voice],
                Gain:        0.2,
            })
        }
    }
    duration := time.Duration(len(chords)) * chordLength
    score, err := synth.NewSequencer(format, duration, tracks[:]...)
    if err != nil {
        panic(err)
    }

    // Run the score into a raw PCM sink so no audio device is required.
    // On Linux, alsa.OpenPlayback[int16] can provide a device sink. Use
    // its negotiated format to build the score and drain it after playback.
    var pcm bytes.Buffer
    sink, err := audio.NewRawSink[int16](&pcm, format, binary.LittleEndian)
    if err != nil {
        panic(err)
    }
    mixer, err := audio.NewMixer(sink, score)
    if err != nil {
        panic(err)
    }
    if err := mixer.Run(context.Background()); err != nil {
        panic(err)
    }

    // Mono signed 16-bit PCM stores one two-byte sample in each frame.
    fmt.Printf("%d chords, %d mono int16 frames\n", len(chords), pcm.Len()/2)
}
```

</details>

<!-- markdownlint-enable MD033 -->
