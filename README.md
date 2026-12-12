<!-- markdownlint-disable MD033 MD041 -->
<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/readme/hero-light.svg">
  <img alt="BeatGlow Audio: read, write, play and analyze audio in pure Go" src="assets/readme/hero-dark.svg" width="100%">
</picture>
<!-- markdownlint-enable MD033 MD041 -->

[Overview](#overview) | [Install](#install) | [Quick start](#quick-start) |
[Core concepts](#core-concepts) | [Formats](#format-support) |
[Packages](#packages) | [CLI](#command-line-utility) | [License](#license)

---

## Overview

BeatGlow Audio decodes and encodes audio files, reads audio CDs and renders
tracker modules, MIDI files and SID tunes through one typed API. Codecs and containers
are written in Go and build with `CGO_ENABLED=0`, so a program that uses them
cross-compiles to a single static binary.

| | |
| --- | --- |
| For | Go programs that read, write, convert, play or analyze audio files, audio CDs, tracker modules, MIDI files and SID tunes |
| Not for | Video decoding or encoding |
| Runs on | Any platform Go supports, since the core is portable Go. Playback uses the native methods on Linux and macOS |
| Depends on | Go modules only, no cgo. Hot paths have amd64 and arm64 assembly with a pure Go fallback (`-tags purego`) |

## Install

```sh
go get github.com/BeatGlow/audio
```

Install the `ba` command line tool with:

```sh
go install github.com/BeatGlow/audio/cmd/ba@latest
```

## Quick start

Play any supported file on the default output device:

```go
// Error handling omitted; the media examples include it.
reader, _ := media.NewReader[float32](ctx, input)
device, _ := driver.OpenPlayback(ctx, "") // SetMixing chooses who downmixes
source, sink, _ := driver.Connect(device, reader)
mixer, _ := audio.NewMixer(sink, source)
_ = mixer.Run(ctx)
_ = device.Drain()
_ = device.Close()
```

Import `github.com/BeatGlow/audio/media/all` to register every built-in
format. To convert instead of play, pass a `media.NewWriter` to the mixer in
place of the device. The [`media` examples](https://pkg.go.dev/github.com/BeatGlow/audio/media#pkg-examples)
show conversion with error handling, plus
[sequencer playback](https://pkg.go.dev/github.com/BeatGlow/audio/driver#example-Connect-Sequencer),
[synthesis](https://pkg.go.dev/github.com/BeatGlow/audio/synth#example-NewScore-ThreeChords)
and [waveforms](https://pkg.go.dev/github.com/BeatGlow/audio/waveform#example-File).

## Core concepts

### Typed planar PCM

`audio.Buffer[T]` holds one slice per channel, in the sample type you pick:
`int16`, `int32`, `float32` and the other `audio.Sample` types. Sources,
sinks, the mixer and the resample and channel mapping adapters all use it.

### One reader, one writer

`media.NewReader[T]` opens any registered container, codec or tracker module
and is an `audio.Source[T]`. `media.NewWriter[T]` takes a container and a
codec value and is an `audio.Sink[T]`. `media.Probe` reports streams and tags
without decoding.

### Formats register on import

Containers, codecs, codec mappings and sequencer formats register themselves
when their package is imported. Import only what you need, or `media/all`.
Your own packages can add formats through the same public API, as
[Extending media](docs/extending.md) describes.

### Gapless and seekable

Readers trim the encoder delay and padding that a file records, and seekable
readers seek to a frame.

### One metadata model

`tag.Metadata` covers ID3v2, Vorbis comments, MP4 and the other native tag
formats, with artwork. Writers store what the container supports, and ICY
streams deliver title updates during playback.

## Format support

✅ means full support and ⚠️ partial support. The
[format profiles](media/README.md#format-profiles) list what each format
supports.

### Containers

| Container | Extensions | Read | Write | Codecs | References |
| --- | --- | :---: | :---: | --- | --- |
| MP3 | `.mp3` | ✅ | ✅ | MP3 | [ISO/IEC 11172-3](https://www.iso.org/standard/22412.html) |
| MP4 | `.m4a` `.mp4` `.m4b` | ✅ | ✅ | AAC, ALAC, FLAC; DTS and Opus read only | [ISO/IEC 14496-12](https://www.iso.org/standard/83102.html), [ISO/IEC 14496-14](https://www.iso.org/standard/79110.html), [FLAC in ISOBMFF](https://github.com/xiph/flac/blob/master/doc/isoflac.txt) |
| WAVE, RF64, BW64 | `.wav` `.wave` | ✅ | ✅ | PCM, G.711 | [Microsoft RIFF 1.0](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/WAVE/Docs/riffmci.pdf), [WAVEFORMATEXTENSIBLE](https://learn.microsoft.com/en-us/windows/win32/api/mmreg/ns-mmreg-waveformatextensible), [EBU Tech 3306](https://tech.ebu.ch/docs/tech/tech3306v1_1.pdf), [ITU-R BS.2088](https://www.itu.int/rec/R-REC-BS.2088) |
| FLAC | `.flac` | ✅ | ✅ | FLAC | [RFC 9639](https://www.rfc-editor.org/rfc/rfc9639.html) |
| Ogg | `.ogg` `.oga` `.opus` | ✅ | ✅ | FLAC, Opus, Vorbis | [RFC 3533](https://datatracker.ietf.org/doc/rfc3533/), [Ogg FLAC 1.0](https://xiph.org/flac/ogg_mapping.html), [RFC 7845](https://www.rfc-editor.org/rfc/rfc7845.html) |
| ADTS | `.aac` `.adts` | ✅ | ✅ | AAC | [ISO/IEC 13818-7](https://www.iso.org/standard/43345.html) |
| AIFF, AIFF-C | `.aif` `.aiff` `.aifc` | ✅ | ✅ | PCM, G.711, IMA4 | [Apple AIFF 1.3](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/AIFF/Docs/AIFF-1.3.pdf), [AIFF-C](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/AIFF/Docs/AIFF-C.9.26.91.pdf) |
| ASF | `.wma` `.asf` | ✅ | ❌ | WMA | [ASF 01.20.05](https://download.microsoft.com/download/7/9/0/790fecaa-f64a-4a5e-a430-0bccdab3f1b4/ASF_Specification.doc) |
| Audio CD | `.cue`, BIN/CUE, drives | ✅ | ❌ | PCM | [IEC 60908](https://webstore.iec.ch/en/publication/3885) |
| WebM | `.webm` | ✅ | ✅ | Opus, Vorbis | [WebM](https://www.webmproject.org/docs/container/) |
| Matroska | `.mka` `.mkv` | ✅ | ✅ | AAC, AC-3, ALAC, DTS, E-AC-3, FLAC, MP3, Opus, PCM, TrueHD, TTA, Vorbis | [RFC 8794](https://www.rfc-editor.org/rfc/rfc8794.html), [RFC 9559](https://www.rfc-editor.org/rfc/rfc9559.html), [Matroska codec mappings](https://www.matroska.org/technical/codec_specs.html) |
| MPEG-TS | `.ts` `.m2ts` `.mts` | ⚠️ | ❌ | AAC, AC-3, E-AC-3, MP3 | [ISO/IEC 13818-1](https://www.iso.org/standard/87619.html) |
| Monkey's Audio | `.ape` `.mac` | ✅ | ❌ | APE | [Monkey's Audio format](https://www.monkeysaudio.com/developers.html) |
| WavPack | `.wv` (`.wvc`) | ✅ | ❌ | WavPack, DSD | [WavPack 4 and 5 block format](https://www.wavpack.com/WavPack5FileFormat.pdf) |
| CAF | `.caf` | ✅ | ✅ | ALAC, PCM, G.711, IMA4 | [Apple CAF 1.0](https://developer.apple.com/library/archive/documentation/MusicAudio/Reference/CAFSpec/CAF_intro/CAF_intro.html) |
| DSF | `.dsf` | ✅ | ✅ | DSD | [Sony DSF 1.01](https://dsd-guide.com/sites/default/files/white-papers/DSFFileFormatSpec_E.pdf) |
| DSDIFF | `.dff` | ✅ | ❌ | DSD, DST | [Philips DSDIFF 1.5](https://www.sonicstudio.com/pdf/dsd/DSDIFF_1.5_Spec.pdf) |
| AC-3, E-AC-3 | `.ac3` `.eac3` `.ec3` | ✅ | ❌ | AC-3, E-AC-3 | [ATSC A/52](https://www.atsc.org/wp-content/uploads/2015/03/A52-2018.pdf), [ETSI TS 102 366](https://www.etsi.org/deliver/etsi_ts/102300_102399/102366/01.04.01_60/ts_102366v010401p.pdf) |
| DTS, DTS-HD | `.dts` `.dtshd` | ✅ | ❌ | DTS | [ETSI TS 102 114](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.06.01_60/ts_102114v010601p.pdf) |
| SACD | `.iso`, network players | ✅ | ❌ | DSD, DST | |
| Dolby TrueHD | `.thd` `.truehd` | ✅ | ❌ | TrueHD | |
| LOAS, LATM | `.loas` `.latm` | ⚠️ | ❌ | AAC | [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html) |
| TTA | `.tta` | ✅ | ✅ | TTA | [TTA1](https://tta.sourceforge.net/en/tta-format-description/) |

### Codecs

| Codec | Encode | Decode | Implementation and references |
| --- | :---: | :---: | --- |
| MP3 | ⚠️ | ✅ | [ISO/IEC 11172-3](https://www.iso.org/standard/22412.html), [ISO/IEC 13818-3](https://www.iso.org/standard/26797.html) |
| AAC-LC | ⚠️ | ⚠️ | [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html), [ISO/IEC 13818-7](https://www.iso.org/standard/43345.html) |
| PCM, integer and float | ✅ | ✅ | |
| FLAC | ✅ | ✅ | [RFC 9639](https://www.rfc-editor.org/rfc/rfc9639.html) |
| Opus | ⚠️ | ⚠️ | [RFC 6716](https://www.rfc-editor.org/rfc/rfc6716.html), [RFC 7845](https://www.rfc-editor.org/rfc/rfc7845.html) |
| HE-AAC v1, v2 | ❌ | ⚠️ | [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html) |
| Vorbis | ✅ | ✅ | [Vorbis I](https://xiph.org/vorbis/doc/Vorbis_I_spec.html) |
| ALAC | ✅ | ✅ | [Apple ALAC format](https://github.com/macosforge/alac/blob/master/ALACMagicCookieDescription.txt) |
| G.711 A-law, mu-law | ✅ | ✅ | [ITU-T G.711](https://www.itu.int/rec/T-REC-G.711-198811-I/en) |
| WMA | ❌ | ⚠️ | |
| Monkey's Audio | ❌ | ✅ | [Monkey's Audio format](https://www.monkeysaudio.com/developers.html) |
| WavPack | ❌ | ✅ | [WavPack coding](https://www.wavpack.com/WavPack.pdf) |
| DSD | ✅ | ✅ | |
| AC-3 | ❌ | ✅ | [ATSC A/52](https://www.atsc.org/wp-content/uploads/2015/03/A52-2018.pdf), [ETSI TS 102 366](https://www.etsi.org/deliver/etsi_ts/102300_102399/102366/01.04.01_60/ts_102366v010401p.pdf) |
| E-AC-3 | ❌ | ⚠️ | [ATSC A/52 Annex E](https://www.atsc.org/wp-content/uploads/2015/03/A52-2018.pdf), [ETSI TS 102 366 Annex E](https://www.etsi.org/deliver/etsi_ts/102300_102399/102366/01.04.01_60/ts_102366v010401p.pdf) |
| DTS, DTS-HD MA | ❌ | ⚠️ | [ETSI TS 102 114](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.06.01_60/ts_102114v010601p.pdf) |
| IMA4 | ✅ | ✅ | [Apple TN1081](https://developer.apple.com/library/archive/technotes/tn/tn1081.html) |
| DST | ❌ | ⚠️ | [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html) |
| Dolby TrueHD | ❌ | ⚠️ | |
| TTA | ✅ | ✅ | [TTA1](https://tta.sourceforge.net/en/tta-format-description/) |

### Sequencers

| Sequencer | Extensions | Playback | Implementation and references |
| --- | --- | :---: | --- |
| MOD | `.mod` | ⚠️ | |
| XM | `.xm` | ⚠️ | [FastTracker 2 XM](https://github.com/milkytracker/MilkyTracker/blob/c955afd0be5dd723f92483e78ca5e272c80ec380/resources/reference/xm-form.txt) |
| IT | `.it` | ⚠️ | [Impulse Tracker ITTECH](https://github.com/jthlim/impulse-tracker/blob/58c44e48dfdf479b186db17df0f2fa494b8c9aa9/ReleaseDocumentation/ITTECH.TXT) |
| S3M | `.s3m` | ⚠️ | AdLib instruments on OPL2, Yamaha YM3812 data sheet |
| STM | `.stm` | ✅ | |
| MTM | `.mtm` | ✅ | |
| MIDI | `.mid` `.midi` `.rmi` | ✅ | [SMF 1.0](https://midi.org/standard-midi-files-specification), [MIDI 1.0](https://midi.org/midi-1-0-core-specifications), [RIFF RMID (RP-029)](https://www.loc.gov/preservation/digital/formats/fdd/fdd000120.shtml), [SoundFont 2.04](https://www.synthfont.com/sfspec24.pdf), SF3, [DLS Level 1 and 2](https://midi.org/dls), [SFZ](https://sfzformat.com/), [GUS patches](https://www.fileformat.info/format/gravis/corion.htm), [timidity.cfg](https://man.archlinux.org/man/timidity.cfg.5), [Freedoom GENMIDI](https://github.com/freedoom/freedoom/tree/master/lumps/genmidi), [Dattorro 1997](https://ccrma.stanford.edu/~dattorro/EffectDesignPart1.pdf) |
| SID | `.sid` `.psid` `.rsid` | ✅[^sid] | [PSID and RSID v1 to v5](https://hvsc.c64.org/download/C64Music/DOCUMENTS/SID_file_format.txt), [Songlengths](https://hvsc.c64.org/download/C64Music/DOCUMENTS/Songlengths.txt), FM Sound Expander (YM3526) |

[^sid]: RSID tunes, BASIC programs included, run on the original C64 KERNAL, BASIC and character ROMs, which the module does not ship: pass them with `sid.WithROMs`, `ba --sid-roms` or `BEATGLOW_SID_ROMS`. PSID tunes need no ROMs. In a 60 s run of every tune in HVSC 85, 57,225 of 57,233 PSID tunes played, and of the RSID tunes 3,307 of 3,335 machine code tunes and 343 of 589 BASIC tunes played; 232 more BASIC programs ran and ended (2026-12-10; `BEATGLOW_HVSC_DIR=<C64Music> BEATGLOW_SID_ROMS=<ROM directory> go test -run 'TestHVSC(P|R)SIDSweep' -timeout 0 ./media/sequencer/sid`). Tunes that need PlaySID samples are not supported.

## Packages

| Package | Description |
| --- | --- |
| [`audio`](https://pkg.go.dev/github.com/BeatGlow/audio) | Defines typed planar PCM and the pieces that move it: buffers, formats and channel layouts, sources and sinks, adapters for rate, layout and sample type, a mixer, and a history window. |
| [`cue`](https://pkg.go.dev/github.com/BeatGlow/audio/cue) | Reads track positions from CUE sheets. |
| [`driver`](https://pkg.go.dev/github.com/BeatGlow/audio/driver) | Lists and opens playback outputs on the host platform. |
| [`driver/alsa`](https://pkg.go.dev/github.com/BeatGlow/audio/driver/alsa) | Discovers ALSA PCM endpoints, opens Linux playback streams and reads raw MIDI input ports. |
| [`driver/coreaudio`](https://pkg.go.dev/github.com/BeatGlow/audio/driver/coreaudio) | Plays PCM through macOS audio output devices. |
| [`dsp`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp) | Analyzes, mixes, and resamples PCM. |
| [`dsp/filter`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp/filter) | Designs and applies finite impulse response filters and delays PCM sources. |
| [`dsp/fourier`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp/fourier) | Computes forward and inverse discrete Fourier transforms over complex samples. |
| [`dsp/loudness`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp/loudness) | Measures integrated loudness and true peak from PCM and applies fixed gain to buffers or playback sources. |
| [`dsp/window`](https://pkg.go.dev/github.com/BeatGlow/audio/dsp/window) | Generates weights for time-domain samples. |
| [`media`](https://pkg.go.dev/github.com/BeatGlow/audio/media) | Reads and writes encoded audio through registered containers, codecs, mappings and sequencers. |
| [`media/all`](https://pkg.go.dev/github.com/BeatGlow/audio/media/all) | Registers every built-in container, codec and sequencer format. |
| [`media/codec/...`](media/codec) | Contains all supported codecs. |
| [`media/container/...`](media/container) | Contains all supported container formats. |
| [`media/sequencer`](https://pkg.go.dev/github.com/BeatGlow/audio/media/sequencer) | The replay engine for module formats. |
| [`media/sequencer/...`](media/sequencer) | Contains all supported sequencer formats: the tracker modules, Standard MIDI Files and SID tunes. MIDI plays SF2, SF3, DLS, SFZ and GUS banks, which load through `synth.LoadBank`. |
| [`synth`](https://pkg.go.dev/github.com/BeatGlow/audio/synth) | Generates typed PCM from tones, sample instruments, FM voices, note sequences and live MIDI input. |
| [`synth/all`](https://pkg.go.dev/github.com/BeatGlow/audio/synth/all) | Registers every built-in wavetable bank format for `synth.LoadBank`. |
| [`synth/midi`](https://pkg.go.dev/github.com/BeatGlow/audio/synth/midi) | Parses and encodes MIDI 1.0 messages, reads and writes Standard MIDI Files, reads RMI files, schedules events to output frames and stamps live input bytes with arrival times. |
| [`synth/opl`](https://pkg.go.dev/github.com/BeatGlow/audio/synth/opl) | Emulates the Yamaha OPL FM chips: YM3526, Y8950, YM3812 and YMF262. |
| [`synth/...`](synth) | Contains the wavetable bank formats, the OPL chips, MIDI and the bank registration bundle. |
| [`tag`](https://pkg.go.dev/github.com/BeatGlow/audio/tag) | Describes audio metadata, including normalized fields, native tags, embedded artwork, and snapshots delivered during playback. |
| [`tag/id3`](https://pkg.go.dev/github.com/BeatGlow/audio/tag/id3) | Reads and writes ID3v2 tags as tag.Metadata. |
| [`tag/vorbis`](https://pkg.go.dev/github.com/BeatGlow/audio/tag/vorbis) | Reads and writes Vorbis comments, the tag format of Vorbis, Opus, Ogg FLAC and native FLAC. |
| [`waveform`](https://pkg.go.dev/github.com/BeatGlow/audio/waveform) | Generates stereo peak envelopes for files, CUE tracks, and live PCM. |

The [format notes](media/README.md) cover profiles, limits and benchmarks.
[Writing audio files](docs/writing.md) covers encoding, tags and output modes.
[Extending media](docs/extending.md) shows how to add a format.
[Compatibility](docs/compatibility.md) covers platforms, errors, the
compatibility policy and updating from earlier APIs.

## Command Line Utility

```sh
ba info song.flac                 # container, streams and tags
ba play song.flac                 # play on the default output
ba play --replaygain album song.flac  # play at the tagged album ReplayGain
ba play --midi-in hw:1,0,0        # play a MIDI keyboard live (Linux); --midi-in list shows ports
ba play song.mid --midi-bank bank.sf2  # play MIDI with a SoundFont
ba transcode song.flac song.m4a   # ALAC in MP4, chosen by extension
ba transcode --format mp4/aac song.flac song.m4a
ba transcode --midi-bank bank.sf3 song.mid song.wav   # render MIDI with a SoundFont (.sf2 or .sf3)
ba transcode --midi-bank piano.sfz song.mid song.wav  # or with an SFZ instrument
ba transcode --midi-bank timidity.cfg song.mid song.wav   # render MIDI with GUS patches
ba transcode --depth 16 song.mid song.flac   # 16-bit FLAC; MIDI to FLAC, ALAC, TTA or AIFF defaults to 24-bit
ba transcode --sid-subtune 2 tune.sid tune.flac   # SID subtune 2, counted from 1
ba transcode --duration 2m30s tune.sid tune.flac  # end a SID tune after 2m30s, needed when neither Songlengths nor the length scan gives one
```

`ba transcode --help` lists every output format.

Output keeps the source depth unless `--depth` names another: a bit count,
or `f32` or `f64` for float. A float source, such as MIDI or MP3, writes
float PCM where the container holds float and 24-bit samples elsewhere. A
depth the codec lacks becomes the narrowest depth that holds it, or the
widest. A `--depth` the codec cannot hold fails:

|Codec|Holds|Without `--depth`|
|---|---|---|
|PCM picked by the container (wave, aifc, caf, matroska, rf64, bw64)|the depths of its PCM codecs, float included|source depth; float stays float|
|PCM picked by aiff|8, 16, 24, 32|source depth; float becomes 24|
|PCM named with a depth, such as `pcm-s24le`|that depth|that depth|
|flac|8 to 32|source depth; float becomes 24|
|alac|16, 20, 24, 32|source depth, 8 becomes 16; float becomes 24|
|tta|8, 16, 24|source depth, 32 becomes 24; float becomes 24|
|alaw, mulaw, ima4|16|16|
|aac, mp3, opus, vorbis, dsd|none|codec input|

## License

BeatGlow Audio is released under the [MIT License](LICENSE).
[THIRD-PARTY.md](THIRD-PARTY.md) lists the notices for code derived from
other projects.
