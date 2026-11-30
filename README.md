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
| Decode audio CDs and BIN/CUE images | [`cdda`](https://pkg.go.dev/github.com/BeatGlow/audio/codec/cdda) |
| Read tags and inspect encoded formats | [`codec`](https://pkg.go.dev/github.com/BeatGlow/audio/codec) |
| Generate file, CUE, and live waveforms | [`waveform`](https://pkg.go.dev/github.com/BeatGlow/audio/waveform) |
| Mix and play PCM | [`audio.NewMixer`](https://pkg.go.dev/github.com/BeatGlow/audio#NewMixer) and [`driver.OpenPlayback`](https://pkg.go.dev/github.com/BeatGlow/audio/driver#OpenPlayback) |
| Analyze samples and resample PCM | [`dsp`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp) |
| Create and play synthesized or tracker audio | [`synth`](https://pkg.go.dev/github.com/BeatGlow/audio/synth) and [`tracker`](https://pkg.go.dev/github.com/BeatGlow/audio/tracker) |

Import the format packages you use. The `codec/all` and `tracker/all`
registration bundles enable the built-in formats.

## Codec support

✓ supported, ✗ unsupported, ◐ partial. Green field means BeatGlow wrote the
implementation. Links credit code, tables, and libraries it uses. See the
[codec and tracker profiles](codec/README.md) for details.

| Codec or format | Encoding | Decoding | Third-party attribution |
| --- | --- | --- | --- |
| PCM (WAVE, RF64, BW64) | ◐ RIFF/WAVE integer mono or stereo | ✓ Integer and float | Green field encoder, [go-wav](https://github.com/tphakala/go-wav) (MIT) reader |
| PCM (AIFF, AIFC) | ◐ Classic AIFF integer mono or stereo | ✓ AIFF and AIFC PCM | Green field |
| PCM (Matroska) | ✗ | ✓ Integer and float | [mkvgo](https://github.com/gravity-zero/mkvgo) (MIT) container reader |
| PCM (CD-DA, BIN/CUE) | ✗ | ✓ | Green field |
| G.711 (WAVE) | ✗ | ✓ A-law and mu-law | [go-wav](https://github.com/tphakala/go-wav) (MIT) |
| FLAC | ✗ | ✓ Native, Ogg, and Matroska | [go-flac](https://github.com/tphakala/go-flac) (MIT) |
| ALAC | ✗ | ◐ Progressive MP4 | [saprobe-alac](https://github.com/mycophonic/saprobe-alac) (Apache-2.0), [Apple ALAC](https://github.com/macosforge/alac) (Apache-2.0) |
| MP3 | ✗ | ✓ MPEG-1, 2, and 2.5 Layer III | [go-mp3](https://github.com/tphakala/go-mp3) (MIT), [minimp3](https://github.com/lieff/minimp3) (CC0) |
| AAC-LC | ✗ | ◐ ADTS mono/stereo, MP4 mono/stereo/5.1, Matroska up to 5.1 | [CloudBurrow](https://github.com/cloudburrow/cloudburrow) (MIT), [aac-go](https://github.com/arabian9ts/aac-go) (Apache-2.0), [WaxFlow](https://github.com/colespringer/waxflow) (MIT), [VisualOn](https://github.com/mstorsjo/vo-aacenc) (Apache-2.0), [go-m4a](https://github.com/tphakala/go-m4a) (MIT) |
| HE-AAC | ✗ | ◐ v1 and v2 in Matroska | [CloudBurrow](https://github.com/cloudburrow/cloudburrow) (MIT), [aac-go](https://github.com/arabian9ts/aac-go) (Apache-2.0), [VisualOn](https://github.com/mstorsjo/vo-aacenc) (Apache-2.0), [libxaac](https://github.com/ittiam-systems/libxaac) (Apache-2.0) tables |
| AC-3 | ✗ | ✓ Standalone and Matroska | [MixMusic](https://github.com/fzn0x/mixmusic) (MIT) |
| E-AC-3 | ✗ | ◐ Standalone and Matroska, selected layouts up to 7.1 | [MixMusic](https://github.com/fzn0x/mixmusic) (MIT) |
| Dolby TrueHD | ✗ | ◐ Channel-based audio in standalone streams and Matroska | [truehdd](https://github.com/truehdd/truehdd) (Apache-2.0) |
| DTS | ✗ | ◐ Core, single-band DTS-HD MA, and supported DTS:X beds in Matroska | Green field decoder, [OxideAV DTS](https://github.com/OxideAV/oxideav-dts) (MIT) tables |
| Opus | ✗ | ◐ Ogg, MP4, and Matroska/WebM, mappings 0, 1, and 255 | [Pion Opus](https://github.com/pion/opus) (MIT) |
| Vorbis | ✗ | ✓ Ogg and Matroska/WebM | [lys-lib](https://pkg.go.dev/github.com/stubbedev/lys-lib/media/vorbis) (MIT) |
| WMA (ASF) | ✗ | ◐ WMA 1, 2, Pro, Lossless, and Voice | Green field decoder, [FFmpeg](https://github.com/FFmpeg/FFmpeg) (LGPL-2.1-or-later) tables |
| DSD (DSF) | ✓ DSD64 to DSD1024 from PCM | ✓ DSD64 to DSD1024 | Green field encoder, [dsd2pcm](https://github.com/clivem/dsd2pcm) (BSD) decimator |
| DSD (DSDIFF) | ✗ | ◐ DSD64 to DSD1024, DST at DSD64 | Green field reader, [dsd2pcm](https://github.com/clivem/dsd2pcm) (BSD) decimator |
| DSD (WavPack) | ✗ | ◐ DSD with a declared sample count | [WavPack](https://github.com/dbry/WavPack) (BSD-3-Clause), [dsd2pcm](https://github.com/clivem/dsd2pcm) (BSD) |
| DSD (SACD) | ✗ | ◐ Decrypted images and compatible network players | Green field reader, [dsd2pcm](https://github.com/clivem/dsd2pcm) (BSD) decimator |
| DSD (headerless) | ✗ | ✓ `codec.OpenRawDSD` and `codec.DecodeDSD` | [dsd2pcm](https://github.com/clivem/dsd2pcm) (BSD) |
| MOD | ✗ | ◐ Four-channel `M.K.` modules | [pt2-clone](https://github.com/8bitbubsy/pt2-clone) (BSD-3-Clause) tables |
| XM | ✗ | ◐ FastTracker 2 XM 1.04 PCM | [ft2-clone](https://github.com/8bitbubsy/ft2-clone) (BSD-3-Clause) tables |
| IT | ✗ | ◐ PCM sample and instrument modes | Green field |
| S3M | ✗ | ◐ Uncompressed PCM and melodic AdLib | [st3play](https://github.com/8bitbubsy/st3play) (BSD-3-Clause) |
| STM | ✗ | ✓ Scream Tracker 2 PCM replay | [st2play](https://github.com/viiri/st2play) (Apache-2.0) |
| MTM | ✗ | ✓ Renaissance GUS and OpenMPT profiles | Green field replay, [st3play](https://github.com/8bitbubsy/st3play) (BSD-3-Clause) GUS resampler |

## Audio CDs and BIN/CUE images

Import `github.com/BeatGlow/audio/codec/cdda` or use `codec/all` to
register CD decoding. Open a `.cue` file with `os.Open` and pass it to
`audio.NewDecoder`. Keep its BINARY files in the sheet directory or a
subdirectory. For a physical disc, open the whole device with
`cdda.OpenDrive("/dev/sr0")` on Linux or `cdda.OpenDrive("/dev/rdiskN")`
on macOS, then pass the returned file to the same decoder.

The decoder plays all recorded audio in disc order. Pass `audio.WithTrack(1)`
to play track 1 alone, or `audio.WithTrack(0)` to select the first pregap
when present. This pregap may contain hidden audio or silence. Reading it
from a physical disc depends on the drive. Audio hidden at the end of a
track plays as part of that track.

`decoder.Metadata().TrackCount()` reports the number of numbered audio
tracks on the disc, even when decoding a single track. Data tracks and the
first pregap are outside this count. The native PCM format is 44.1 kHz,
16-bit stereo. Close the decoder and the file supplied to it after use.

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

### [Playback a module](https://pkg.go.dev/github.com/BeatGlow/audio#example-Mixer-Float32Playback)

```go
package main

import (
    "context"
    "fmt"
    "io"
    "os"

    "github.com/BeatGlow/audio"
    "github.com/BeatGlow/audio/driver"
    "github.com/BeatGlow/audio/tracker"
    "github.com/BeatGlow/audio/tracker/xm"
)

func main() {
    ctx := context.Background()
    input, err := os.Open("song.xm")
    if err != nil {
        panic(err)
    }
    defer func() { _ = input.Close() }()

    // Decode a preview into one float32 slice per channel.
    decoder, err := audio.NewDecoder[float32](ctx, input)
    if err != nil {
        panic(err)
    }
    preview := make(audio.Buffer[float32], len(decoder.PCMFormat().Layout))
    for ch := range preview {
        preview[ch] = make([]float32, 256)
    }
    n, readErr := decoder.ReadFrames(preview)
    if err := decoder.Close(); err != nil {
        panic(err)
    }
    if readErr != nil && readErr != io.EOF {
        panic(readErr)
    }
    fmt.Printf("Decoded %d preview frames\n", n)

    // Rewind the same file and load the tracker song for playback.
    if _, err := input.Seek(0, io.SeekStart); err != nil {
        panic(err)
    }
    song, err := xm.Load(input)
    if err != nil {
        panic(err)
    }
    fmt.Printf("Playing %s\n", song.Title)
    replay, config, err := xm.NewReplay[float32](song)
    if err != nil {
        panic(err)
    }

    device, err := driver.OpenPlayback(ctx, 48000, 2)
    if err != nil {
        panic(err)
    }
    defer func() { _ = device.Close() }()

    // The tracker player renders directly in the device's negotiated format.
    player, err := tracker.NewReplayPlayer(device.PCMFormat(), replay, config)
    if err != nil {
        panic(err)
    }
    mixer, err := audio.NewMixer(device, player)
    if err != nil {
        panic(err)
    }
    if err := mixer.Run(ctx); err != nil {
        panic(err)
    }
    if err := device.Drain(); err != nil {
        panic(err)
    }
}

```

### [Synthesize coords](https://pkg.go.dev/github.com/BeatGlow/audio/synth#example-NewSequencer-ThreeChords)

```go
package main

import (
    "context"
    "time"

    "github.com/BeatGlow/audio"
    "github.com/BeatGlow/audio/driver"
    "github.com/BeatGlow/audio/synth"
)

func main() {
    ctx := context.Background()
    device, err := driver.OpenPlayback(ctx, 48000, 2)
    if err != nil {
        panic(err)
    }
    defer func() { _ = device.Close() }()

    // Synthesize int16 PCM at the device's rate and channel layout.
    output := device.PCMFormat()
    format := output
    format.Encoding = audio.Encoding{
        Kind: audio.SignedPCM,
        Bits: 16,
    }

    const chordLength = 500 * time.Millisecond
    chords := [][3]float64{
        {261.63, 329.63, 392.00}, // C major: C4, E4, G4.
        {349.23, 440.00, 523.25}, // F major: F4, A4, C5.
        {392.00, 493.88, 587.33}, // G major: G4, B4, D5.
    }

    // Each track plays one note from each chord. The tracks share a start time.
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

    // The default output accepts float32 PCM.
    source, err := audio.ConvertSource[float32](score, output.Encoding)
    if err != nil {
        panic(err)
    }
    mixer, err := audio.NewMixer(device, source)
    if err != nil {
        panic(err)
    }
    if err := mixer.Run(ctx); err != nil {
        panic(err)
    }
    if err := device.Drain(); err != nil {
        panic(err)
    }
}

```

### [Read FLAC metadata](https://pkg.go.dev/github.com/BeatGlow/audio#example-NewDecoder-FlacMetadata)

```go
package main

import (
    "context"
    "fmt"
    "os"

    "github.com/BeatGlow/audio"
    _ "github.com/BeatGlow/audio/codec/all"
)

func main() {
    ctx := context.Background()
    input, err := os.Open("song.flac")
    if err != nil {
        panic(err)
    }
    defer func() { _ = input.Close() }()

    decoder, err := audio.NewDecoder[float32](ctx, input)
    if err != nil {
        panic(err)
    }
    defer func() { _ = decoder.Close() }()

    // The initial snapshot contains file tags and artwork before any PCM reads.
    metadata := decoder.Metadata()
    for _, field := range metadata.SourceTags() {
        for _, value := range field.Values {
            fmt.Printf("%s: %s\n", field.Name, value)
        }
    }
    for _, image := range metadata.Artwork() {
        fmt.Printf("Artwork: %s, role %v, %d bytes, %q\n",
            image.MIMEType,
            image.Role,
            image.Size,
            image.Description,
        )
    }
}
```
