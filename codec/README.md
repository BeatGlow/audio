# Audio codecs

`audio.NewDecoder[T]` pulls typed planar PCM from FLAC, MP3, RIFF/RF64/BW64 WAVE,
AIFF/AIFC, DSF, DSDIFF, DSD in WavPack, ADTS AAC-LC, progressive or fragmented
AAC and Opus MP4, progressive ALAC MP4, Ogg Vorbis, Ogg Opus, Ogg FLAC,
standalone AC-3, E-AC-3, TrueHD, ASF/WMA, Monkey's Audio (APE), and
Matroska/WebM. AIFF, APE, ASF, MP4, and Matroska use a seekable input. All decoding runs on the caller's goroutine.
Import an individual format package, `codec/all`, or `tracker/all` to register
the formats the application uses.

Codec subpackages define their payload identifiers as `Identifier`.
Container registrations use `Format`, such as `wave.Format`.
Use `ogg.NewWriter` from `codec/ogg` to mux Ogg packets.

AAC-LC reads 1024-sample access units in ADTS, MP4, and Matroska.
It supports standard channel configurations from mono through 5.1
at the thirteen indexed AAC sample rates. ADTS and MP4 return signed
16-bit PCM for mono and stereo and float32 planes for surround. In 5.1
the plane order is front left, front right, center, LFE, back left, back
right. Matroska publishes float32 for all layouts. MP4 and Matroska
also accept mono and stereo layouts declared in a program config element.
ADTS reads one raw data block per transport frame.
See the [AAC-LC format references](../internal/aaclc/UPSTREAM.md).

MP4 HE-AAC v1 and v2 return planar float32 at the decoded rate. The decoder
handles explicit SBR, in-band SBR in the first 16 access units, and parametric
stereo. It applies the track's presentation edit at the output rate.
Header inspection reports the core rate for streams that signal SBR solely
in-band. See the [AAC source and fixture notes](../internal/heaac/UPSTREAM.md).

`PCMFormat()` returns an `audio.Format` with the sample rate, speaker order,
and decoded encoding.
`ReadFrames` fills caller-owned planes. `NextBlock` returns a read-only
block that stays valid until the next read, seek, or close. Both advance
the same decoder. The requested type `T` selects the output encoding.
Integer PCM is right-justified. Floating-point output preserves headroom.
The caller owns and closes the input. Seekable decoders can implement
`audio.FrameSeeker`, while a known extent is available through
`audio.FrameCounter` and `audio.DurationSource`.

AC-3 and E-AC-3 work as standalone syncframe streams and in Matroska. Import
`codec/dolby` for standalone decoding from a file or forward-only reader.
The Dolby decoder publishes planar
float32 at the sample rate and speaker layout signaled by the first syncframe.
E-AC-3 supports independent programs up to 5.1 at 32, 44.1, or 48 kHz,
and 7.1 programs with a matching dependent rear pair or dependent replacement
surrounds and rears. Other dependent layouts, reduced rates, and enhanced
coupling return an unsupported-format error. See the [Dolby source notice](../internal/dolby/PROVENANCE.md).
TrueHD works as a standalone FBA stream, with or without the optional SMPTE
timestamp header, and in Matroska. Import `codec/truehd` for standalone
decoding from a file or forward-only reader. The decoder returns signed
24-bit PCM for the highest supported channel-based presentation in native
speaker order. Standalone AC-3, E-AC-3, and TrueHD decode sequentially.
See the [TrueHD source notice](../internal/truehd/UPSTREAM.md) for the
supported FBA syntax and fixture sources.
Matroska DTS supports Core audio and single-band DTS-HD Master Audio.
The lossless decoder handles independent and Core-dependent XLL channel
sets, including frames spread across container packets. It decodes the
channel-based bed of supported DTS:X streams. See the [DTS source and fixture notes](../internal/dts/README.md)
for lossless coding modes. The Core decoder also supports non-joint 6.1
XCh and 64-fold LFE interpolation. See the [DTS Core fixture notes](../internal/dts/CORE.md)
for the supported syntax.
BeatGlow reads Matroska and WebM audio with its own EBML block reader.
Audio tracks can share a file with video or subtitles. The reader handles
SimpleBlock, BlockGroup, and Xiph, fixed-size, and EBML lacing. It requires
the track headers before the first cluster.
Matroska AAC publishes planar float32. The decoder supports AAC-LC and
HE-AAC v1/v2, including downsampled SBR and in-band parametric stereo on
a declared stereo presentation. See the [AAC source and fixture notes](../internal/heaac/UPSTREAM.md)
for the supported ASC and frame syntax. See the [Opus source and fixture notes](../internal/opus/UPSTREAM.md)
for supported Opus mappings and decoder provenance.

Ogg and Matroska/WebM Vorbis use the MIT-licensed [lys-lib packet decoder](https://pkg.go.dev/github.com/stubbedev/lys-lib@v0.3.21/media/vorbis).
Vorbis returns signed 16-bit PCM at the encoded sample rate in Vorbis speaker
order. Ogg playback reads the first supported logical stream sequentially
from a file or forward-only reader and checks page CRCs. Ogg Opus applies
pre-skip and end trimming at 48 kHz. Ogg FLAC retains the source bit depth
and sample rate. File-backed Ogg Opus and Ogg FLAC expose `audio.FrameSeeker`
and `audio.FrameCounter`. The first seek or frame-count query builds an Ogg
page index. Import `codec/opus` for Ogg and MP4 Opus, or `codec/flac`
for native and Ogg FLAC.

MP4 Opus reads progressive and fragmented files through a seekable input.
The decoder uses the MP4 presentation window to trim PCM. When an encoder
omits the edit list, it uses pre-skip from the Opus configuration box.
MP4 Opus seeks through its sample tables. Both Opus containers decode
pre-roll before returning PCM at the requested frame.

Import `codec/wma` or `codec/all` for WMA 1, WMA 2, WMA Pro, WMA
Lossless, and WMA Voice playback from seekable ASF files. WMA Pro supports standard
bitstreams and rejects the low-bit-rate bandwidth extension. WMA Lossless
preserves 16-bit and 24-bit signed PCM. WMA Voice supports mono speech
streams. ASF content descriptions and
extended descriptors supply text metadata. Exact frame seeking decodes
from the beginning to rebuild codec history, so seek time grows with the
target frame. Playback also accepts variable-size ASF packets, multiple
codec blocks in an ASF media object, and finite broadcast captures with
an unspecified Data Object size. See the [bitstream and table sources](../internal/wma/TABLES.md).

MOD (four-channel `M.K.`, `M!K!`, and `N.T.`), XM, IT, S3M, STM, and MTM use stereo signed 16-bit
PCM at 48 kHz by default. Pass `audio.WithSampleRate(rate)` to render a
tracker at another rate or require a matching native file rate. Tracker
decoding reads the module at open and renders one pass on demand. Its
initial metadata includes the module title. Use the individual tracker
packages to select a specific replay profile or repeat behavior.

XM supports FastTracker 2 XM 1.04 PCM with native effects and instrument
envelopes. IT supports PCM sample and instrument modes, including note
actions, envelopes and filter macros. The tracker packages expose optional
FastTracker 2 and Impulse Tracker WAV replay settings. The verification
guides describe the reference settings and comparison limits.
[XM verification](../internal/test/tracker/xm-verification/README.md) and
[IT verification](../internal/test/tracker/it-verification/README.md).

If a decoder cannot supply the requested rate directly, `WithSampleRate`
resamples. Matching rates skip resampling.
Converted frame counts, metadata positions, and seeks use the
output rate. For seekable inputs, the converter calculates the native frame
offset and reads the samples needed to restore filter history. Forward-only
inputs remain forward-only.

The STM and MTM integration fixtures in `testdata` come from the
[STM generator](../internal/test/tracker/stm-verification/reference/generate-fixtures.py)
and [MTM generator](../internal/test/tracker/mtm-verification/reference/generate-fixtures.py).

## Monkey's Audio decoding

Import `codec/ape` or `codec/all` to decode seekable APE files. APE 3.99
supports up to 32 channels at all five compression levels, with 8-, 16-,
24-, and 32-bit integer PCM or 32-bit IEEE float. The decoder also reads
earlier mono and stereo bitstreams, including original 2.10 files and
all of the legacy Fast, Normal, High, and Extra High predictor families.
Early files may use the `.mac` extension.

The vendor accepts marker 4110 on 3.99 payloads, which this decoder
supports. Tests of that marker used 3.99 vendor-encoded files rewritten
with the alternate marker. The original reported 4110 files remain
unavailable for comparison.

The decoder checks each frame's PCM CRC or legacy sample sum when
present. It supports sample-exact seeking, including across 4 GiB seek-table
rollovers. It recognizes leading ID3v2 tags and reads APEv1 and APEv2
text tags, APEv2 cover art, and trailing ID3v1 tags. Channel positions
come from stored WAVE masks and AIFF channel descriptions when present.
See the [Monkey's Audio theory notes](https://www.monkeysaudio.com/theory.html)
and the [documented APE bitstream behavior](https://github.com/OxideAV/oxideav-ape#building-blocks).
See the [archival predictor notes](https://codecs.multimedia.cx/2013/03/more-about-monkeys-audio-filter-changes/)
for the older filter families.

```sh
ba info album.ape
ba transcode album.ape album.flac
ba transcode - album.m4a < album.ape
ba transcode --format wav-float32 float.ape float.wav
ba transcode wide.ape wide.rf64
```

With `-`, the CLI stages standard input in a temporary file for seeking.
Use float WAVE for bit-preserving float conversion and WAVE or RF64 for
integer files with more than eight channels.

## DSD decoding and playback

Import `codec/dsd` or `codec/all` to decode SACD images, DSF, DSDIFF, and WavPack DSD
through `audio.NewDecoder`. DSF, uncompressed DSDIFF, WavPack DSD, and
headerless DSD cover DSD64 through DSD1024 in the 44.1 and 48 kHz families.
DST-compressed DSDIFF and SACD use DSD64 with one to six channels.

The PCM defaults are 88.2 and 96 kHz for the two rate families. Pass
`audio.WithSampleRate(768000)` to request 768 kHz PCM. The filters remove
ultrasonic DSD noise and introduce a short delay. Seekable DSF and
uncompressed DSDIFF support exact frame seeks. Seekable DSF and DSDIFF
can also read embedded ID3v2 tags.

The `bitstream` package for these APIs is `codec/dsd/bitstream`.

| Input | Entry point for packed DSD | Optional runtime library |
| --- | --- | --- |
| DSF or uncompressed DSDIFF | `bitstream.OpenDSD` | |
| DST-compressed DSDIFF | `bitstream.OpenDSD` | |
| Mono, stereo, or multichannel WavPack DSD with a declared sample count | `bitstream.OpenDSD` | |
| Headerless, byte-interleaved DSD | `bitstream.OpenRawDSD` with the bit rate, speaker order, sample count, and bit order | |
| SACD ISO or a disc transport exposing decrypted sectors | `bitstream.OpenSACD` with a sized `io.ReaderAt` | |
| A physical disc in a compatible networked SACD player | `bitstream.OpenSACDRemote` with the SACD Ripper server's address | |

SACD uses the same `audio.WithTrack` option as audio CD. Pass
`audio.WithTrack(2)` to select track 2 or `audio.WithTrack(0)` for the first
pregap when available. Omit the option to play the whole area. The default
is the stereo area when present. Use `bitstream.OpenSACD` or `bitstream.OpenSACDRemote`
with `SACDOptions.Multichannel` to select the multichannel area. Both accept
`audio.WithTrack`. `decoder.Metadata().TrackCount()` reports the area total
even when playback is limited to one track. A physical disc
requires a compatible drive or reader that supplies decrypted SACD sectors.
`bitstream.OpenSACDRemote` reads those sectors directly from a compatible SACD
Ripper server on port 2002 (or the port supplied in its address).
Pass the resulting source to `bitstream.DecodeDSD[T]` to get PCM at a chosen
rate, or pass it directly to Linux `alsa.PlayDSD` with an explicit `hw:`
endpoint and `alsa.DSDNative` or `alsa.DSDOverPCM`. For another bit-perfect
transport, `audio.NewDoPReader` produces packed 24-bit DoP words and reports
the carrier rate. The DAC has to accept the selected mode and rate.

The [DSD source and fixture notes](dsd/UPSTREAM.md) record the licenses.

## FLAC encoding

Pass `flac.Native{}`, `flac.Ogg{}`, or `flac.Matroska{}` from `codec/flac`
to `audio.NewEncoder[T]` and write planar signed PCM. All three accept one to
eight channels at every integer depth from 8 through 32 bits. They write
assigned speakers in WAVE mask order followed by discrete channels in their
input order. A zero mask signals fully discrete audio. For mixed or fully
discrete layouts, the `BEATGLOW_CHANNEL_LAYOUT` Vorbis comment stores the
original order and custom labels when needed. FLAC decoders restore that
layout. With only a speaker mask, they label discrete channels by their
one-based plane index.

The frame encoder chooses among constant, fixed predictor with Rice coding,
and verbatim subframes by encoded size. Call `Close` to write any remaining
samples and finalize the stream.

In native and Ogg FLAC, `audio.WithEncodeMetadata` writes standard music
tags and custom Vorbis comments, along with embedded artwork. Use a source
tag with the `vorbis` namespace or an empty namespace for custom comments.
Matroska writes music tags and artwork in the container. Artwork must be
readable during `NewEncoder`. Add `audio.WithStrictEncodeMetadata()` to
reject unsupported metadata. Values such as `TRACKNUMBER=03/12` and
`DISCNUMBER=2/3` keep their original text. The parser reads the combined
total when the corresponding explicit track or disc total is absent.

Seekable native FLAC destinations receive the final sample count, frame
size range, and PCM MD5 checksum in STREAMINFO. For Ogg FLAC and forward-only
native FLAC, `audio.WithEncodeFrameCount` supplies the sample count when
known. These streams record the frame sizes and checksum as unknown.
BeatGlow reads and writes frames and metadata from
[RFC 9639](https://www.rfc-editor.org/rfc/rfc9639.html). Ogg FLAC uses
[mapping 1.0](https://xiph.org/flac/ogg_mapping.html).

## Ogg Opus encoding

Pass `opus.Ogg{}` from `codec/opus` to `audio.NewEncoder[float32]`.
The encoder accepts planar PCM at 8, 12, 16, 24, or 48 kHz. It supports
the standard Opus speaker layouts from mono through 7.1 and maps the
input planes by speaker position. Call `Close` to flush encoder delay
and trim the end to the input duration on the 48 kHz Opus clock.

Encoding uses [gopus](https://github.com/thesyncim/gopus) (BSD)
and works with cgo disabled. `audio.WithEncodeMetadata` writes Vorbis
comments. Strict metadata mode rejects artwork.

## Ogg Vorbis encoding

Pass `vorbis.Ogg{}` from `codec/vorbis` to `audio.NewEncoder[float32]`.
The encoder accepts planar PCM at the input sample rate and maps standard
Vorbis speaker layouts from mono through 7.1 by speaker position. It clamps
samples to [-1, 1] and treats NaN as silence. Set `Ogg.Quality` from -1 to 10
for VBR encoding. The zero value selects quality 3.

The encoder writes to a forward-only destination with or without a declared
frame count. Call `Close` to drain packets and trim the stream to the exact
input duration. `audio.WithEncodeMetadata` writes standard music tags and
custom Vorbis comments. The encoder skips artwork by default and rejects it
in strict metadata mode.

The pure-Go packet encoder follows the [Vorbis I specification](https://xiph.org/vorbis/doc/Vorbis_I_spec.html).
It uses fixed 1024-sample windows, independent channel coding, and spectral
quantization controlled by the quality setting.

## Matroska and WebM encoding

Use one of these specs with `audio.NewEncoder` to write a single audio track.

| Codec | Matroska | WebM |
| --- | --- | --- |
| PCM | `matroska.PCM{}` or `matroska.PCM{BigEndian: true}` for integer PCM | |
| FLAC | `flac.Matroska{}` | |
| AAC-LC | `aac.Matroska{}` | |
| Opus | `opus.Matroska{}` | `opus.Matroska{WebM: true}` |
| Vorbis | `vorbis.Matroska{}` | `vorbis.Matroska{WebM: true}` |

The compressed specs use the same PCM formats and layouts as their other
containers. For PCM, use the conventional unmasked WAVE layout for one to
eight channels. Supported sample formats are unsigned 8-bit, signed 16-,
24-, and 32-bit, and little-endian float32 and float64.

A forward-only output uses an unknown-size Segment and bounded clusters.
A seekable output gets the Segment size and duration when closed. The
writer emits no seek index. It writes title, artist, album, album artist,
genre, date, track number, and disc number. Strict metadata mode rejects
artwork and unsupported fields.

Use `bitstream.NewWriter` from `codec/matroska/bitstream` to mux complete audio
packets with their timestamps, durations, codec setup, and any discard padding.
In Matroska, this also covers pre-encoded HE-AAC, AC-3, E-AC-3, TrueHD, and DTS.
The WebM profile accepts Opus and Vorbis.

```sh
ba transcode input.wav output.mka
ba transcode --format matroska-flac input.wav output.mka
ba transcode input.wav output.webm
ba transcode --format webm-vorbis input.wav output.webm
```

The `.mka` and `.mkv` extensions select little-endian integer PCM. The CLI
rounds signed PCM up to a supported depth of 16, 24, or 32 bits. Use
`matroska-pcm-be`, `matroska-float32`, or `matroska-float64` to select
another PCM mapping. The `.webm` extension selects Opus, which uses
48 kHz unless you pass `--sample-rate`.

## ALAC encoding

Use `alac.MP4{}` from `codec/alac` with `audio.NewEncoder[int32]` and an
`io.WriteSeeker`. The encoder writes progressive MP4 and finalizes the sample
table when closed. BeatGlow implements the ALAC packet stream and its
progressive MP4 container. It accepts signed 16-, 20-, 24-, and 32-bit PCM in the
standard ALAC layouts for one to eight channels. It writes title, artist,
album, album artist, genre, date, track and disc numbers, and JPEG or PNG cover
art.

`ba transcode input.wav output.m4a` selects ALAC from the extension. `.mp4`
also selects ALAC. Use `--format alac` to select it explicitly. The CLI keeps
supported signed PCM depths and rounds other signed PCM depths up to the next
supported depth.

## AAC-LC encoding

Pass `aac.ADTS{}` or `aac.MP4{}` to `audio.NewEncoder[float32]` with mono or
stereo PCM at an indexed AAC sample rate from 7350 through 96000 Hz.
`BitrateKbps` sets the raw AAC bitrate ceiling. The default allows up to
96 kb/s per channel, subject to the AAC frame size limit. The encoder
uses long windows and varies the quantization by scalefactor band.

ADTS writes to any `io.Writer` and supports optional ID3v2.4 metadata.
Its decoded timeline includes 1024 samples of encoder priming and any
final packet padding. Progressive MP4 requires an `io.WriteSeeker`.
It writes the original sample range in an edit list and stores metadata
in iTunes atoms.

```sh
ba transcode input.wav output.aac
ba transcode --format aac-mp4 input.wav output.m4a
```

## MP3 encoding

Pass `mp3.CBR{}` from `codec/mp3` to `audio.NewEncoder[float32]`. The
encoder accepts normalized planar PCM in [-1, 1] at 44.1 or 48 kHz with
`audio.MonoLayout` or `audio.StereoLayout`. The default bitrate is
192 kb/s. Set `BitrateKbps` to a listed MPEG-1 Layer III bitrate.

Use `audio.WithEncodeFrameCount` with the positive input sample count per
channel to write to any `io.Writer`. Unknown-length output requires a
seekable writer so `Close` can update the Info frame. Call `Close` to
flush the audio and finalize the delay and padding fields used for gapless
playback. `audio.WithEncodeMetadata` writes ID3v2.4 tags and artwork.

The [MP3 stream profile](mp3/UPSTREAM.md) covers decoding, free format,
and corruption reporting.

## Encoded format and metadata

`audio.ReadSourceFormat` inspects the encoded codec and native sample rate
from the reader's current position and returns `(codec, sampleRateHz)`.
It restores a seekable reader's position. A nonseekable input can be consumed by up to 64 KiB. Header
inspection works without decoder registration. WAVE reports PCM, A-law, or
mu-law from its format chunk. For Matroska and WebM, the
probe uses track metadata before the first cluster and reports the preferred
supported audio track's encoded SamplingFrequency. The separately declared
OutputSamplingFrequency and the decoded PCM rate can differ. For DSF and
uncompressed DSDIFF, the reported rate is the one-bit rate in Hz.

`audio.ReadMetadata` reads tags through an existing `io.ReaderAt` without
changing the file position or decoding PCM. It returns a `tag.Metadata`
snapshot. MP3 reads leading ID3v2 tags.
Ogg Vorbis and Ogg Opus read Vorbis comments. Native and Ogg FLAC read
Vorbis comments and picture blocks. WAVE reads RIFF INFO and
embedded ID3, and AIFF reads native text and embedded ID3. Both chunk-based
readers can report tags after the audio data. AAC, ALAC, and Opus share the MP4
reader for file and selected-track metadata, including iTunes and keyed
QuickTime tags and embedded covers. Matroska reads file and selected-track
tags, album-level targets, and embedded image attachments. Use the
`tag` keys for normalized lookups or `Metadata.SourceTags` for the original
field names and values. `Metadata.Artwork` returns `tag.Artwork` descriptors.
Call `Artwork.Open` to read the original encoded bytes through an independent
reader. Close that reader after use. Keep file-backed inputs open until the
artwork reader closes. When an older ID3 tag uses whole-tag
unsynchronization, metadata scanning stops at the first image because the
image bytes determine the positions of later frames. ID3v2.4 can skip the
image using the frame size. An unsynchronized frame without a data length
indicator reports a picture size of -1.

On forward-only inputs, decoders retain leading ID3 artwork and FLAC picture
blocks as they pass through the stream. An artwork snapshot can be reopened
after the decoder and stream close. Leading ID3 and WAVE tag buffering use a
16 MiB budget. FLAC artwork uses the decoder's 64 MiB metadata budget.

A decoder exposes an initial `tag.Metadata` snapshot via `Metadata()`. Call
`TakeMetadataUpdates()` on the decoding goroutine to drain `tag.Update` values through
the output already read. A successful seek replaces the pending updates
with a snapshot at the new frame. Forward-only WAVE playback reports the
tags before its audio data chunk.

For an HTTP body, pass the parsed ICY metadata interval and optional station
name in `audio.WithICY(interval, stationName)`. The decoder strips the metadata records
as input arrives and delivers title changes at the following decoded block
boundary. ICY positions are approximate. HTTP requests and input ownership
stay with the caller. Progressive MP4 and Matroska still require a seekable
source.

## Benchmarks

We ran these benchmarks in BeatGlow Player before moving the codecs to
BeatGlow Audio. We used Go 1.27.3, one scheduler thread, and seven runs per
variant. The ARM64 host was an Apple M2 running macOS. The AMD64 host was
an Intel N100 running Linux. Each result is the median for a five-second
fixture held in memory. The benchmark target was 300 ms, or 250 ms for WAVE.
The benchmark includes opening the reader and consuming the whole input.
It excludes playback, disk and network I/O, and waveform rendering.

| Reader and fixture | ARM64 upstream to BeatGlow | AMD64 upstream to BeatGlow | Allocated bytes/op upstream to BeatGlow |
| --- | ---: | ---: | ---: |
| [FLAC v1.5.0](flac/UPSTREAM.md), stereo 16-bit at 48 kHz | 6.472 to 3.752 ms (42% lower) | 8.810 to 6.565 ms (25% lower) | 191,048 to 75,164 |
| [ALAC v1.0.0-rc3](alac/NOTICE.md), stereo 16-bit at 48 kHz | 8.587 to 7.199 ms (16% lower) | 14.602 to 12.628 ms (14% lower) | 173,992 to 98,088 |
| [MP3 v0.4.0](mp3/UPSTREAM.md), stereo at 44.1 kHz, 128 kb/s | 8.845 to 8.527 ms (4% lower) | 14.285 to 13.730 ms (4% lower) | 126,505 to 65,712 |
| MP3, mono at 22.05 kHz, 48 kb/s | 3.926 to 3.795 ms (3% lower) | 6.597 to 6.309 ms (4% lower) | 119,145 to 65,712 |
| [WAVE v1.1.2](https://github.com/tphakala/go-wav/tree/beb60def69fe22f168e330df4d29d6cb3d855292), stereo 16-bit at 48 kHz | 234 to 190 us (19% lower) | 445 to 344 us (23% lower) | 165,120 to 103,640 |
| WAVE, 5.1 24-bit at 96 kHz | 3.307 to 2.530 ms (23% lower) | 6.674 to 4.850 ms (27% lower) | 148,760 to 87,256 |
| WAVE, stereo float32 at 48 kHz | 496 to 429 us (14% lower) | 1,011 to 756 us (25% lower) | 132,360 to 70,872 |
| [M4A v0.8.0](../internal/m4a/UPSTREAM.md), progressive AAC-LC | 11.90 to 11.77 us (1% lower) | 23.06 to 23.32 us (1% higher) | 81,504 to 81,464 |
| M4A, fragmented AAC-LC | 15.71 to 16.09 us (2% higher) | 30.26 to 31.16 us (3% higher) | 82,688 to 82,656 |

The WAVE, MP3, and ALAC results predate the current implementations.

The FLAC, ALAC and AAC fixtures use seeded pink noise on one channel and an
881 Hz tone on the other. FLAC and ALAC baselines read upstream's packed PCM
and consume the same signed samples as the BeatGlow planar callbacks. FLAC
frame CRC checks are enabled in both variants. WAVE uses deterministic
generated data. Its baseline deinterleaves upstream's packed output into
reused planes before passing them to the same consumer.

The MP3 fixtures were encoded with libmp3lame from synthesized stereo tones
and a 997 Hz mono sine. The upstream reader's float32 PCM and the BeatGlow
callback matched sample-for-sample after normalization to signed 32-bit PCM.
Both MP3 cases use five allocations per operation, down from twelve. The
MP3 timing ranges overlap in repeated runs.

Both M4A readers fill a reused packet buffer and consume the same AAC access
units without decoding them. The progressive reader saves two allocations
per operation and the fragmented reader saves one. The timings are close to
upstream.
