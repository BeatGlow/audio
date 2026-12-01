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

The AAC, MP3, and APE packages enable leading ID3v2 tags. Decoder metadata
includes those tags and artwork alongside metadata from the audio payload.

`ba transcode` uses the output extension to select a registered encoder.
For example, `ba transcode input.flac output.m4a` writes ALAC. Add
`--format aac-mp4` to write AAC-LC. For `.oga`, specify `--format`.

## Codec support

A warning means partial support. Green field marks code written from scratch.

| Format | Encode | Decode | Implementation and references |
| --- | :---: | :---: | --- |
| PCM (WAVE, RF64)[^wave] | ✅ | ✅ | Green field, [RIFF/WAVE 1.0](codec/wave/FORMAT.md), [EBU Tech 3306](https://tech.ebu.ch/docs/tech/tech3306v1_1.pdf) |
| PCM (BW64)[^bw64] | ✅ | ✅ | Green field, [ITU-R BS.2088](https://www.itu.int/rec/R-REC-BS.2088) |
| PCM (AIFF, AIFF-C)[^aiff] | ✅ | ✅ | Green field, [Apple AIFF 1.3](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/AIFF/Docs/AIFF-1.3.pdf), [AIFF-C](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/AIFF/Docs/AIFF-C.9.26.91.pdf) |
| PCM (Matroska)[^matroska] | ✅ | ✅ | Green field, [RFC 8794](https://www.rfc-editor.org/rfc/rfc8794.html), [RFC 9559](https://www.rfc-editor.org/rfc/rfc9559.html), [PCM mappings](https://www.matroska.org/technical/codec_specs.html#a_pcmfloatieee) |
| PCM (CD-DA, BIN/CUE) | ❌ | ✅ | Green field, [IEC 60908](https://webstore.iec.ch/en/publication/3885) |
| G.711 (WAVE)[^wave] | ✅ | ✅ | Green field, [ITU-T G.711](https://www.itu.int/rec/T-REC-G.711-198811-I/en) |
| G.711 (AIFF-C)[^aiff] | ✅ | ✅ | Green field, [ITU-T G.711](https://www.itu.int/rec/T-REC-G.711-198811-I/en) |
| IMA4 (AIFF-C)[^aiff] | ✅ | ✅ | Green field, [Apple TN1081](https://developer.apple.com/library/archive/technotes/tn/tn1081.html) |
| FLAC (native, Ogg, Matroska)[^flac] | ✅ | ✅ | Green field, [RFC 9639](https://www.rfc-editor.org/rfc/rfc9639.html) and [Ogg mapping 1.0](https://xiph.org/flac/ogg_mapping.html) |
| ALAC (M4A/MP4)[^alac] | ✅ | ✅ | Green field, [Apple ALAC format](https://github.com/macosforge/alac/blob/master/ALACMagicCookieDescription.txt) |
| Monkey's Audio (APE)[^ape] | ❌ | ✅ | Green field, [Monkey's Audio format](https://www.monkeysaudio.com/developers.html) |
| MP3[^mp3] | ⚠️ | ✅ | Green field, [ISO/IEC 11172-3](https://www.iso.org/standard/22412.html), [ISO/IEC 13818-3](https://www.iso.org/standard/26797.html) |
| AAC-LC (ADTS, MP4, Matroska)[^aac-lc] | ⚠️ | ⚠️ | Green field codec, [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html), [ISO/IEC 13818-7](https://www.iso.org/standard/43345.html) |
| HE-AAC v1/v2 (MP4, Matroska)[^mp4-aac] | ❌ | ⚠️ | Green field codec, [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html) |
| AC-3 | ❌ | ✅ | [MixMusic](https://github.com/fzn0x/mixmusic) (MIT) |
| E-AC-3[^dolby-dts] | ❌ | ⚠️ | [MixMusic](https://github.com/fzn0x/mixmusic) (MIT) |
| Dolby TrueHD[^dolby-dts] | ❌ | ⚠️ | [truehdd](https://github.com/truehdd/truehdd) (Apache-2.0) |
| DTS[^dolby-dts] | ❌ | ⚠️ | Green field, [ETSI TS 102 114](internal/dts/README.md) |
| Opus[^opus] | ⚠️ | ⚠️ | [gopus](https://github.com/thesyncim/gopus) (BSD) encoder, [Pion Opus](https://github.com/pion/opus) (MIT) decoder |
| Vorbis (Ogg)[^vorbis] | ✅ | ✅ | Green field encoder ([Vorbis I](https://xiph.org/vorbis/doc/Vorbis_I_spec.html), [RFC 3533](https://datatracker.ietf.org/doc/rfc3533/)), [lys-lib](https://pkg.go.dev/github.com/stubbedev/lys-lib/media/vorbis) (MIT) decoder |
| Vorbis (Matroska/WebM)[^matroska] | ✅ | ✅ | Green field [Vorbis I](https://xiph.org/vorbis/doc/Vorbis_I_spec.html) encoder, [lys-lib](https://pkg.go.dev/github.com/stubbedev/lys-lib/media/vorbis) (MIT) decoder |
| WMA (ASF)[^wma] | ❌ | ⚠️ | Green field, [ASF 01.20.05 and WMA bitstream notes](internal/wma/TABLES.md) |
| DSD (DSF)[^dsd] | ✅ | ✅ | Green field, [Sony DSF 1.01](https://dsd-guide.com/sites/default/files/white-papers/DSFFileFormatSpec_E.pdf) |
| DSD (DSDIFF)[^dsd] | ❌ | ⚠️ | Green field, [Philips DSDIFF 1.5](https://www.sonicstudio.com/pdf/dsd/DSDIFF_1.5_Spec.pdf) |
| DSD (WavPack)[^dsd] | ❌ | ⚠️ | [WavPack](https://github.com/dbry/WavPack) (BSD) |
| DSD (SACD)[^dsd] | ❌ | ⚠️ | Green field, [sacd-spec](internal/dsd/UPSTREAM.md#compressed-audio-and-sacd) |
| DSD (headerless) | ❌ | ✅ | Green field |
| MOD[^trackers] | ❌ | ⚠️ | Green field, [ProTracker 2 and NoiseTracker 2](internal/test/tracker/mod-verification/README.md), [PC multichannel](internal/test/tracker/mod-verification/reference/PC-ARCHIVE.md) |
| XM[^trackers] | ❌ | ⚠️ | Green field, [FastTracker 2 XM 1.04](internal/test/tracker/xm-verification/README.md) |
| IT[^trackers] | ❌ | ⚠️ | Green field, [Impulse Tracker PCM](internal/test/tracker/it-verification/README.md) |
| S3M[^trackers] | ❌ | ⚠️ | [st3play](https://github.com/8bitbubsy/st3play) (BSD) |
| STM | ❌ | ✅ | [st2play](https://github.com/viiri/st2play) (Apache-2.0) |
| MTM | ❌ | ✅ | Green field replay ([MultiTracker, OpenMPT](internal/test/tracker/mtm-verification/README.md)), [st3play](https://github.com/8bitbubsy/st3play) (BSD) GUS resampler |

[^wave]: WAVE and RF64 support integer and float PCM, WAVEFORMATEXTENSIBLE speaker masks and valid bits, and G.711 A-law and mu-law. Writers use ID3v2.4 for tags and artwork. See [WAVE encoding options](docs/encoder-api.md#writing-wave-and-aiff).

[^bw64]: BW64 supports WAVE audio with 64-bit chunk sizes. Broadcast Wave `bext` and ADM metadata are outside this profile.

[^aiff]: AIFF and AIFF-C `NONE` support signed PCM from 1 to 32 bits. AIFF-C also writes 16-bit `twos` and `sowt`, `fl32` and `fl64`, G.711 A-law and mu-law, and IMA4. IMA4 pads the final packet group to 64 frames. Legacy ACE and MACE compression are outside this profile. Writers support channel descriptions and ID3v2.4 tags and artwork. See [AIFF encoding options](docs/encoder-api.md#writing-wave-and-aiff).

[^matroska]: The green field Matroska and WebM audio container follows [RFC 9559](https://www.rfc-editor.org/rfc/rfc9559.html) and the [Matroska codec mappings](https://www.matroska.org/technical/codec_specs.html). Matroska PCM supports unsigned 8-bit, signed 16-, 24-, and 32-bit integer in either byte order, and IEEE float32 and float64. See [Matroska and WebM encoding](codec/README.md#matroska-and-webm-encoding).

[^alac]: ALAC reads and writes progressive MP4 with signed 16-, 20-, 24-, and 32-bit PCM in the standard layouts for one to eight channels. See [ALAC encoding](codec/README.md#alac-encoding).

[^ape]: APE 3.99 reads up to 32 channels of 8-, 16-, 24-, or 32-bit integer PCM or 32-bit IEEE float. The decoder also reads the earlier mono and stereo bitstream families, including the original 2.10 files and all four archival compression modes. See [APE decoding and conversion](codec/README.md#monkeys-audio-decoding).

[^aac-lc]: AAC-LC writes mono or stereo in ADTS, progressive MP4, and Matroska. It reads standard 1024-sample configurations from mono through 5.1 in ADTS, MP4, and Matroska. MP4 and Matroska also read mono and stereo program configurations. See [AAC-LC encoding](codec/README.md#aac-lc-encoding).

[^mp4-aac]: HE-AAC reads 1024-sample AAC-LC cores with dual-rate or downsampled SBR. HE-AAC v2 adds parametric stereo.

[^dolby-dts]: E-AC-3 supports selected layouts up to 7.1. TrueHD decodes channel-based presentations. Matroska supports DTS Core, single-band DTS-HD Master Audio, and the channel beds of supported DTS:X streams.

[^flac]: Native, Ogg, and Matroska FLAC write one to eight channels of signed PCM at every integer depth from 8 through 32 bits. Native and Ogg write Vorbis comments and embedded artwork. Matroska writes container text tags. See [FLAC encoding](codec/README.md#flac-encoding) for layout support.

[^mp3]: MP3 reads MPEG-1, MPEG-2, and MPEG-2.5 Layer III. It writes MPEG-1 CBR at 44.1 and 48 kHz from mono or stereo float32 PCM. See [MP3 encoding](codec/README.md#mp3-encoding).

[^opus]: Ogg, Matroska, and WebM Opus encoding use pure Go and support mapping families 0 and 1. Opus decoding supports mapping families 0, 1, and 255 in Ogg, MP4, and Matroska/WebM.

[^vorbis]: [Ogg Vorbis encoding](codec/README.md#ogg-vorbis-encoding) uses pure Go and supports mono through 7.1.

[^wma]: WMA supports versions 1 and 2, Pro, Lossless, and Voice within the documented profiles.

[^dsd]: DSF writes DSD64 through DSD1024 from PCM. DSF and uncompressed DSDIFF read those rates, and DSDIFF supports DST at DSD64. WavPack requires a declared sample count. SACD needs decrypted sectors or a compatible network player.

[^trackers]: MOD covers four-channel ProTracker 2 `M.K.` and `M!K!`, NoiseTracker 2 `N.T.`, and signed PCM PC modules with `xCHN`, `xxCH`, or `xxCN` signatures and up to 32 channels. The PC profile mixes to stereo in software. XM covers FastTracker 2 XM 1.04 PCM, IT covers PCM sample and instrument modes, and S3M covers uncompressed PCM and melodic AdLib.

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

Integer PCM codes are right-justified. An `int32` slice can hold 18-bit samples,
for example. Pass the source's `PCMFormat().Encoding` to
`Samples.ToFloatWithEncoding` or `Samples.ToComplexWithEncoding` to normalize a
channel. `Samples.ToInt16WithEncoding` and `Samples.ToInt32WithEncoding` convert
to signed 16-bit and 32-bit PCM using the source's valid bit depth.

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
