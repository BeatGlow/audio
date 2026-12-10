# Media formats

The `media` package reads and writes encoded audio. `media.NewReader[T]`
pulls typed planar PCM from every container, codec and sequencer format in the
[format tables](../README.md#format-support), and `media.NewWriter[T]` writes
PCM to the formats listed in [Writing audio files](../docs/writing.md). All
decoding runs on the caller's goroutine.

A format is a container, a codec, or both. Containers live in
`media/container/<name>`, codecs in `media/codec/<name>`, and sequencer formats
in `media/sequencer/<name>`. Importing a package registers it. `media/all`
registers every built-in format, and `media/container/all`, `media/codec/all`
and `media/sequencer/all` register one kind each. Applications that need fewer
formats import the individual packages. A new format needs only a
registration. See [Extending media](../docs/extending.md).

AIFF, APE, ASF and MP4 need a seekable input and report
`media.ErrSeekRequired` otherwise. Matroska, WebM, Ogg, FLAC, TTA, WAVE,
DTS, DSF, DSDIFF, AC-3, E-AC-3 and TrueHD read forward-only input. WAVE reads
forward-only input when its tags come before the audio. CAF reads
forward-only input for fixed-size formats. The caller owns and closes the
input.

## Format profiles

A warning sign in the [format tables](../README.md#format-support) marks
partial support. Each profile says what a format supports, and the later
sections give the details.

Leading ID3v2 tags work in front of every file container once the `id3`
container is registered, which `media/container/all` does. CAF, Matroska,
WebM, MP4, Ogg, SACD and audio CD do not import it themselves.

WAVE, RF64 and BW64
: WAVE and RF64 hold integer and float PCM with WAVEFORMATEXTENSIBLE speaker
  masks and valid bits, and G.711 A-law and mu-law. BW64 is WAVE with 64-bit
  chunk sizes, without Broadcast Wave `bext` and ADM metadata. Writers use
  ID3v2.4 for tags and artwork. `ba transcode` writes RF64 for `.rf64` and
  BW64 for `.bw64`. See [WAVE encoding
  options](../docs/writing.md#writing-wave-and-aiff).

AIFF and AIFF-C
: AIFF and AIFF-C `NONE` hold signed PCM from 1 to 32 bits. AIFF-C also
  writes 16-bit `twos` and `sowt`, `fl32` and `fl64`, G.711 A-law and
  mu-law, and IMA4. AIFF-C counts IMA4 in groups of 64 frames and cannot
  record the padding of the last group, so readers return it as silence,
  where CAF records the valid frames and trims it. Legacy ACE and MACE
  compression are outside this profile. Writers support channel descriptions
  and ID3v2.4 tags and artwork. See [AIFF encoding
  options](../docs/writing.md#writing-wave-and-aiff).

CAF
: CAF reads and writes ALAC, signed integer PCM of 8 to 32 bits and IEEE
  float32 and float64 in either byte order, G.711 and IMA4. Unsigned 8-bit
  PCM has no CAF form, and AAC in CAF is outside this profile.

Matroska and WebM
: Matroska and WebM follow [RFC
  9559](https://www.rfc-editor.org/rfc/rfc9559.html) and the [Matroska codec
  mappings](https://www.matroska.org/technical/codec_specs.html). Matroska
  writes PCM as unsigned 8-bit, signed 16-, 24- and 32-bit integer in either
  byte order, and little-endian IEEE float32 and float64. The muxer also
  carries pre-encoded HE-AAC, AC-3, E-AC-3, TrueHD and DTS packets from a
  demuxer.

MP4
: MP4 reads progressive and fragmented files, edit lists and iTunes
  metadata, and writes progressive files. It reads and writes AAC, ALAC and
  FLAC, and reads Opus and DTS.

TTA
: TTA1 holds 8-, 16- and 24-bit signed integer PCM with one to eight
  channels, as `.tta` files and as `A_TTA1` in Matroska. Password-protected
  files are rejected.

WavPack
: WavPack 4 and 5 decode integer PCM up to 32 bits and IEEE float32, and a
  hybrid `.wv` file plays its lossy stream alone or restores the original
  samples with its `.wvc` file. Files from before WavPack 4 and files in a
  wrapper are not read.

FLAC
: Native, Ogg, Matroska and MP4 FLAC write one to eight channels of signed
  PCM at every integer depth from 8 through 32 bits.

ALAC
: ALAC reads and writes signed 16-, 20-, 24- and 32-bit PCM in the standard
  layouts for one to eight channels, in MP4, Matroska (`A_ALAC`) and CAF.

Monkey's Audio
: APE 3.99 reads up to 32 channels of 8-, 16-, 24- or 32-bit integer PCM or
  32-bit IEEE float, and the decoder also reads the earlier mono and stereo
  bitstreams.

MP3
: MP3 reads MPEG-1, MPEG-2 and MPEG-2.5 Layer III. It writes MPEG-1 CBR at
  44.1 and 48 kHz from mono or stereo float32 PCM.

AAC
: AAC-LC writes mono or stereo in ADTS, progressive MP4 and Matroska, and
  reads standard 1024-sample configurations from mono through 5.1 in ADTS,
  MP4 and Matroska. HE-AAC reads 1024-sample AAC-LC cores with dual-rate or
  downsampled SBR, and HE-AAC v2 adds parametric stereo.

E-AC-3, TrueHD and DTS
: E-AC-3 supports selected layouts up to 7.1. TrueHD decodes channel-based
  presentations. DTS reads Core, single-band DTS-HD Master Audio and the
  channel beds of supported DTS:X streams, from Matroska, MP4, plain `.dts`
  streams and `.dtshd` files. Core in the little-endian and 14-bit word
  packings, DTS Express and HRA extensions other than XLL are not decoded.

Opus
: Ogg, Matroska and WebM Opus encoding use pure Go and support mapping
  families 0 and 1. Opus decoding supports mapping families 0, 1 and 255 in
  Ogg, MP4 and Matroska/WebM.

Vorbis
: [Ogg Vorbis encoding](#ogg-vorbis-encoding) uses pure Go and supports mono
  through 7.1.

WMA
: WMA supports versions 1 and 2, Pro, Lossless and Voice within the
  documented profiles.

DSD
: DSF writes DSD64 through DSD1024 from PCM. DSF and uncompressed DSDIFF
  read those rates, and DSDIFF supports DST at DSD64. WavPack DSD requires a
  declared sample count. SACD needs decrypted sectors or a compatible
  network player.

Sequencers
: MOD, XM, IT and S3M play within the profiles of [Tracker
  modules](#tracker-modules). STM and MTM play fully. MIDI plays Standard
  MIDI Files and RMI with a built-in General MIDI bank. SID plays PSID and
  RSID v1 to v5 tunes as described in [SID tunes](#sid-tunes); tunes that
  need PlaySID samples are not supported.

## Reading PCM

`PCMFormat()` returns an `audio.Format` with the sample rate, speaker order,
and decoded encoding.
`ReadFrames` fills caller-owned planes. `NextBlock` returns a read-only
block that stays valid until the next read, seek, or close. Both advance
the same reader. The requested type `T` must match what the codec produces, as
described in [the codec input table](../docs/writing.md#pcm-buffers).
Integer PCM is right-justified. Floating-point output preserves headroom.
Seekable readers can implement `audio.FrameSeeker`, while a known extent is
available through `audio.FrameCounter` and `audio.DurationSource`.

Choose `T` for the PCM your code reads or writes. For example,
`media.NewReader[float32](ctx, input)` yields floating-point samples.
Read them into an `audio.Buffer[float32]` with one slice per channel.
The Go type describes storage. Use `PCMFormat()` to check the sample rate,
channel layout, and encoding.

Because integer PCM is right-justified, an `int32` slice can hold 18-bit
samples. Pass the source's `PCMFormat().Encoding` to
`Samples.ToFloatWithEncoding` or `Samples.ToComplexWithEncoding` to normalize a
channel. `Samples.ToInt16WithEncoding` and `Samples.ToInt32WithEncoding` convert
to signed 16-bit and 32-bit PCM using the source's valid bit depth.

A mixer needs sources and a sink with the same sample type and PCM format.
For an integer sink, use its sample type, such as `int16`, and adapt the source
with [`audio.ConvertSource`](https://pkg.go.dev/github.com/BeatGlow/audio#ConvertSource)
if the sample type or encoding differs.

## Audio CDs and BIN/CUE images

Import `github.com/BeatGlow/audio/media/container/all` and
`github.com/BeatGlow/audio/media/codec/all` (or `media/codec/pcm`) to register
CD reading. Open a `.cue` file with `os.Open` and pass it to `media.NewReader`.
Keep its BINARY files in the sheet directory or a subdirectory. For a
physical disc, call `cdda.OpenDevice("/dev/sr0")` on Linux or
`cdda.OpenDevice("/dev/rdiskN")` on macOS, then pass the returned device to
the same reader.

The reader plays all recorded audio in disc order. Pass `media.WithTrack(1)`
to play track 1 alone, or `media.WithTrack(0)` to select the first pregap
when present. This pregap may contain hidden audio or silence. Reading it
from a physical disc depends on the drive. A track runs up to the start of the
next audio track (its `INDEX 01` in a CUE sheet), so audio hidden at the end of
a track, such as the next track's `INDEX 00` pregap, plays as part of that
track.

`reader.Metadata().TrackCount()` reports the number of numbered audio
tracks on the disc, even when decoding a single track. Data tracks and the
first pregap are outside this count. The native PCM format is 44.1 kHz,
16-bit stereo. Close the reader and the file supplied to it after use.

## AAC decoding

AAC-LC reads 1024-sample access units in ADTS, MP4, and Matroska.
It supports standard channel configurations from mono through 5.1
at the thirteen indexed AAC sample rates. The AAC decoder emits float32
planes. In 5.1 the plane order is front left, front right, center, LFE, back
left, back right. MP4 and Matroska
also accept mono and stereo layouts declared in a program config element.
ADTS reads one raw data block per transport frame.

MP4 HE-AAC v1 and v2 return planar float32 at the decoded rate. The decoder
handles explicit SBR, in-band SBR in the first 16 access units, and parametric
stereo. It applies the track's presentation edit at the output rate.
Header inspection reports the core rate for streams that signal SBR solely
in-band.

## Dolby and DTS decoding

AC-3 and E-AC-3 work as standalone syncframe streams and in Matroska. The
Dolby decoder publishes planar
float32 at the sample rate and speaker layout signaled by the first syncframe.
E-AC-3 supports independent programs up to 5.1 at 32, 44.1, or 48 kHz,
and 7.1 programs with a matching dependent rear pair or dependent replacement
surrounds and rears. Other dependent layouts, reduced rates, and enhanced
coupling return an unsupported-format error.
TrueHD works as a standalone FBA stream, with or without the optional SMPTE
timestamp header, and in Matroska. The decoder returns signed
24-bit PCM for the highest supported channel-based presentation in native
speaker order. Standalone AC-3, E-AC-3, and TrueHD decode sequentially.
DTS supports Core audio and single-band DTS-HD Master Audio, in Matroska, in
MP4, as a plain `.dts` stream and in `.dtshd` files. A plain stream has no
length, so on seekable input it counts frames by one scan of its headers.
The Core decoder emits float32 and the lossless decoder emits signed integers.
The lossless decoder handles independent and Core-dependent XLL channel
sets, including frames spread across container packets. It decodes the
channel-based bed of supported DTS:X streams. The Core decoder also supports non-joint 6.1
XCh and 64-fold LFE interpolation. Core in the little-endian and 14-bit word
packings, DTS Express and HRA extensions other than XLL are not decoded.

## Matroska and WebM decoding

BeatGlow reads Matroska and WebM audio with its own EBML block reader.
Audio tracks can share a file with video or subtitles. The reader handles
SimpleBlock, BlockGroup, and Xiph, fixed-size, and EBML lacing. It requires
the track headers before the first cluster.
Matroska AAC publishes planar float32. The decoder supports AAC-LC and
HE-AAC v1/v2, including downsampled SBR and in-band parametric stereo on
a declared stereo presentation.

## Ogg and Opus decoding

Ogg and Matroska/WebM Vorbis return signed 16-bit PCM at the encoded sample rate in Vorbis speaker
order. Ogg playback reads the first supported logical stream sequentially
from a file or forward-only reader and checks page CRCs. Ogg Opus applies
pre-skip and end trimming at 48 kHz. Ogg FLAC retains the source bit depth
and sample rate. File-backed Ogg Opus and Ogg FLAC expose `audio.FrameSeeker`
and `audio.FrameCounter`. The first seek or frame-count query builds an Ogg
page index.

MP4 Opus reads progressive and fragmented files through a seekable input.
The decoder uses the MP4 presentation window to trim PCM. When an encoder
omits the edit list, it uses pre-skip from the Opus configuration box.
MP4 Opus seeks through its sample tables. Both Opus containers decode
pre-roll before returning PCM at the requested frame.

## WMA

WMA 1, WMA 2, WMA Pro, WMA
Lossless, and WMA Voice play from seekable ASF files. WMA Pro supports standard
bitstreams and rejects the low-bit-rate bandwidth extension. WMA Lossless
preserves 16-bit and 24-bit signed PCM. WMA Voice supports mono speech
streams. ASF content descriptions and
extended descriptors supply text metadata. WMA 1 and 2 without noise
substitution seek from checkpoints at least 4096 samples apart. Exact frame
seeking in the other variants decodes from the beginning to rebuild codec
history, so seek time grows with the target frame. Playback also accepts variable-size ASF packets, multiple
codec blocks in an ASF media object, and finite broadcast captures with
an unspecified Data Object size.

## Tracker modules

MOD, XM, IT, S3M, STM and MTM use stereo signed 16-bit PCM at 48 kHz by
default. Pass `media.WithRateHz(rate)` to render a sequencer at another
rate. Sequencer decoding reads the module at open and renders one pass on demand.
Its initial metadata includes the module title. Use the individual sequencer
packages to select a specific replay profile or repeat behavior. The
verification guides describe the reference settings, fixtures and limits of
each comparison.

| Format | Profile and verification |
| --- | --- |
| MOD | Four-channel ProTracker 2 `M.K.` and `M!K!`, and `N.T.` with NoiseTracker 2 rules, with a Paula mixer. Signed PCM PC modules with `xCHN`, `xxCH` or `xxCN` signatures and up to 32 channels mix to stereo in software. [MOD verification](../internal/test/sequencer/mod-verification/README.md) |
| XM | FastTracker 2 XM 1.04 PCM with keymaps, native effects and envelopes. [XM verification](../internal/test/sequencer/xm-verification/README.md) |
| S3M | Uncompressed PCM and melodic AdLib. [S3M verification](../internal/test/sequencer/s3m-verification/README.md) |
| STM | Mono Scream Tracker 2 replay with selectable 2.2, 2.24 and 2.3 driver behavior. [STM verification](../internal/test/sequencer/stm-verification/README.md) |
| IT | PCM sample and instrument modes, including compressed samples, note actions, envelopes and filter macros. [IT verification](../internal/test/sequencer/it-verification/README.md) |
| MTM | Renaissance Gravis UltraSound and OpenMPT software mixing profiles. `mtm.NewReplay` falls back to OpenMPT for patterns with fewer than 64 rows. [MTM verification](../internal/test/sequencer/mtm-verification/README.md) |

The registered MOD decoder uses PAL CIA for `M.K.` and `M!K!` and PAL VBlank
for `N.T.`. `mod.NewReplay` without options picks the same Paula engine and header dialect. Use
`mod.WithDialect(mod.NoiseTracker)` for
an older NoiseTracker song carrying `M.K.`, or select `mod.PALVBlank` or
`mod.NTSCVBlank` explicitly. NTSC uses a nominal 60 Hz display interrupt. The
XM and IT packages expose optional FastTracker 2 and Impulse Tracker WAV
replay settings.

The STM and MTM integration fixtures in `testdata` come from the
[STM generator](../internal/test/sequencer/stm-verification/reference/generate-fixtures.py)
and [MTM generator](../internal/test/sequencer/mtm-verification/reference/generate-fixtures.py).

## MIDI and RMI

The MIDI sequencer plays Standard MIDI Files (`.mid`, `.midi`) and RIFF
MIDI files (`.rmi`) through the synthesizer in `synth`. It renders stereo
PCM at 48 kHz (`sequencer.DefaultRateHz`) unless `media.WithRateHz` asks
for another rate.

- Bank: by default the built-in General MIDI bank, `synth.DefaultBank`,
  plays the Freedoom GENMIDI instruments on an emulated YM3812 (OPL2).
- Other banks: `synth.LoadBank` loads a SoundFont 2 or 3 (`.sf2`, `.sf3`),
  DLS (`.dls`), SFZ (`.sfz`) or Gravis UltraSound bank, either one patch
  (`.pat`) or a TiMidity configuration (`.cfg`). It picks the format by
  signature, then by extension; import `synth/all` to register every
  format. Pass the bank to `midi.WithBank`, or name the file with
  `ba --midi-bank` on `ba info`, `ba transcode` and `ba play`. A bank with
  one preset, such as an SFZ file or a single patch, plays on every melodic
  channel, and channel 10 plays only percussion kits. The DLS collection
  embedded in an RMI file plays over the chosen bank, and programs it lacks
  come from that bank.
- Output: `NewFloatSource` renders 32-bit float, full scale 1.0, with the
  synth mix unrounded and unclipped. The media readers use it. `NewSource`
  renders signed 32-bit PCM in int32, rounded to nearest with ties away
  from zero and clipped.
- Depth: `ba transcode` writes float PCM where the container holds float,
  else 24-bit integers in FLAC, ALAC, TTA and integer PCM, and 16-bit in
  A-law, mu-law and IMA4. `--depth` picks another depth. Integer output
  rounds to nearest, ties away from zero, and clips at full scale. AAC,
  MP3, Opus and Vorbis encode the float samples.
- End: after the last event the song ends when every voice has finished,
  when the tail of `midi.WithTail` runs out (10 seconds by default; a
  negative tail counts as zero), or when the output has stayed below one
  least significant bit for 100 ms, whichever comes first. The 100 ms of
  quiet stay in the output. The bit is that of the encoding named by
  `midi.WithOutputEncoding` or `media.WithOutputEncoding`, which
  `ba transcode` sets to its output depth; float output uses 2^-23 of full
  scale, the bit of 24-bit PCM. Without it, an integer replay uses its own
  bit and a float replay 2^-23.
- Seeking: replays and sources implement `audio.FrameSeeker`. A forward
  seek renders and discards the frames in between, and a backward seek
  renders again from the start, so the cost grows with the target frame.

## SID tunes

The SID sequencer plays PSID and RSID tunes of the Commodore 64 by running
their 6510 code on an emulated machine. It renders stereo 16-bit PCM at
48 kHz (`sequencer.DefaultRateHz`) unless `media.WithRateHz` asks for
another rate.

- Subtunes: the tune's start song plays by default. `media.WithTrack(n)`,
  `sid.WithSubtune(n)` and `ba --sid-subtune n` pick subtune n, counted
  from 1.
- Length: `sid.WithDuration` (`ba --duration`) wins. Otherwise the length
  comes from a database passed to `sid.WithSongLengths`
  (`ba --sid-songlengths`), else from the song length table of a version 5
  file, else from the built-in HVSC Songlengths database. A tune with none
  of these is scanned in the background for the point where it falls silent
  or starts to repeat; the source implements `sid.LengthWaiter` for callers
  that need the length first.
- ROMs: RSID tunes run on the original C64 BASIC, KERNAL and character
  ROMs, which the module does not ship. Pass them with `sid.WithROMs`
  (`ba --sid-roms`) or name their directory in `BEATGLOW_SID_ROMS`; without
  them the source fails with `sid.ErrNoROMs`. PSID tunes need no ROMs.
- FM Sound Expander: a version 5 tune with the FM OPL flag gets a YM3526 at
  $DF00. Such a tune is not scanned, so without a listed length it plays on.
- Stereo: chips are mixed to mono by default. `sid.WithStereo(width)`
  (`ba --sid-stereo`) pans the chips of a tune with several SIDs, by the
  version 5 layout where the header gives one.
- Benchmarks of the SID core are in
  [BENCHMARKS.md](sequencer/sid/internal/sid/BENCHMARKS.md).

## Sample rate conversion

If a decoder cannot supply the requested rate directly, `media.WithRateHz`
resamples. Matching rates skip resampling.
Converted frame counts, metadata positions, and seeks use the
output rate. For seekable inputs, the converter calculates the native frame
offset and reads the samples needed to restore filter history. Forward-only
inputs remain forward-only.

## CAF

CAF reads and writes ALAC, signed integer PCM of 8 to 32 bits in either byte
order, IEEE float32 and float64 in either byte order, G.711 A-law and mu-law,
and IMA4. Unsigned 8-bit PCM has no CAF form. A file in another format, such
as AAC, is identified by `ba info` and `media.Probe`, and reading it returns
`media.ErrUnsupported`. Files carry `chan` channel layouts and `info` text tags.
Seeking uses the `pakt` packet table, and priming frames become the stream's
pre-skip. A `data` chunk of unknown size reads to the end of the file for
fixed-size packets. Forward-only input needs fixed-size packets, so PCM, G.711
and IMA4 stream and ALAC does not. A forward-only writer holds ALAC in memory
because the packet table must come before audio of unknown length.

## IMA4

The IMA4 encoder writes 64 frames per channel packet and pads the final group
with zero PCM, recording the padding as a trim on the last packet. CAF stores
the number of valid frames, so its readers trim the padding. AIFF-C counts IMA4
in groups of 64 frames and has no field for the padding, so AIFF readers return
it as silence. A one-frame source reads back as one frame from CAF and as 64
frames from AIFF-C.

## TTA

TTA1 reads and writes 8-, 16- and 24-bit signed integer PCM with one to eight
channels, as `.tta` files and as `A_TTA1` in Matroska. Channels are stored in
the WAVE order for their count, because TTA1 has no channel mask. Files are
seekable from the seek table. Readers take ID3v2 tags at the start and APEv2 or
ID3v1 tags at the end. Writers add ID3v2.4 tags only. The encoder output is
byte-identical to FFmpeg's, apart from the APEv2 encoder tag FFmpeg appends.
Password-protected files are rejected. FFmpeg takes the length of the last
frame in Matroska from the segment duration, so write Matroska to a seekable
destination for it to play to the end.

## Codecs in other containers

Several codecs travel in more than one container. The mappings below are in
addition to each codec's own file format.

| Codec | Container | Native identifier | Access |
| --- | --- | --- | --- |
| FLAC | MP4 | `fLaC` entry with a `dfLa` box | Read and write. The sample table carries the frame durations. |
| ALAC | Matroska | `A_ALAC`, with the 24-byte ALAC configuration as CodecPrivate | Read and write |
| ALAC | CAF | `alac` format ID with a `kuki` cookie | Read and write |
| DTS | MP4 | `dtsc`, `dtsh`, `dtsl` and `dtse` entries, and the `mp4a` form ffmpeg writes | Read only |
| TTA | Matroska | `A_TTA1`, with the TTA1 file header as CodecPrivate | Read and write |
| Opus | MP4 | `Opus` entry | Read only |
| AC-3, E-AC-3, TrueHD, DTS | Matroska | `A_AC3`, `A_EAC3`, `A_TRUEHD`, `A_DTS` | Read, and the muxer carries their pre-encoded packets |

## Monkey's Audio decoding

Import `media/container/ape` and `media/codec/ape`, or the bundles, to decode seekable APE files. APE 3.99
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
rollovers. It recognizes leading ID3v2 tags through the `id3` container and reads APEv1 and APEv2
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
ba transcode --format wave/pcm-f32le float.ape float.wav
ba transcode wide.ape wide.rf64
```

With `-`, the CLI stages standard input in a temporary file for seeking.
Use float WAVE for bit-preserving float conversion and WAVE or RF64 for
integer files with more than eight channels.

## WavPack decoding

Import `media/container/wavpack` and `media/codec/wavpack`, or the bundles
`media/container/all` and `media/codec/all`, then open the `.wv` file with
`media.NewReader`. Integer samples keep their stored bit depth. Float32 files keep
the original sample bits when they are lossless.

A hybrid file has a lossy `.wv` stream and an optional `.wvc` correction file.
When the input is a file (an `*os.File`), the reader looks for `name.wvc` in the same
directory and restores the original samples when it finds one. For other inputs,
name the input with `media.WithInputName` and supply the sibling with
`media.WithOpenFile`. Without a correction file, the lossy stream plays.

```sh
ba info input.wv
ba transcode input.wv output.flac
ba transcode --format wave/pcm-f32le input.wv output.wav
```

FLAC and ALAC outputs convert float input to integer PCM.

## DSD decoding and playback

Import `media/container/dsf`, `media/container/dsdiff`,
`media/container/wavpack`, `media/container/sacd` and `media/codec/dsd`, or
the bundles, to read SACD images, DSF, DSDIFF, and WavPack DSD
through `media.NewReader`. DSF, uncompressed DSDIFF and WavPack DSD
cover DSD64 through DSD1024 in the 44.1 and 48 kHz families.
DST-compressed DSDIFF and SACD use DSD64 with one to six channels.

The PCM defaults are 88.2 and 96 kHz for the two rate families. Pass
`media.WithRateHz(768000)` to request 768 kHz PCM. The filters remove
ultrasonic DSD noise and introduce a short delay. Seekable DSF and
uncompressed DSDIFF support exact frame seeks. Seekable DSF and DSDIFF
can also read embedded ID3v2 tags.

Packed one-bit audio is a separate path. `media.NewDSDSource(demuxer, stream)`
returns a `media.DSDSource` from a demuxer, expanding DST on the way. The
source reports a `media.DSDFormat` and implements `io.Seeker` when the demuxer
can seek packets. Pass it to `alsa.PlayDSD` from `driver/alsa`, or to
`media.NewDoPReader`.

| Input | Packed DSD |
| --- | --- |
| DSF, DSDIFF (uncompressed or DST) or WavPack DSD with a declared sample count | Open the demuxer from the registered container, then call `media.NewDSDSource` |
| SACD ISO or a disc transport exposing decrypted sectors | `sacd.Container{}.NewDemuxer` with a sized input, then `media.NewDSDSource` |
| A physical disc in a compatible networked SACD player | `sacd.OpenRemote` with the SACD Ripper server's address, then as for an SACD ISO |

SACD uses the same `media.WithTrack` option as audio CD. Pass
`media.WithTrack(2)` to select track 2 or `media.WithTrack(0)` for the first
pregap when available. Omit the option to play the whole area. The default
`sacd.Preferred` opens the stereo area when present and the multichannel
area otherwise. Set `sacd.Container{Areas: sacd.Multichannel}` to select
the multichannel area, which `media.NewDSDSource(demuxer, 0)` then reads, or
`sacd.Both` to open both areas as two streams, stereo first, and pass the
stream index to `media.NewDSDSource`. The reader's
`Metadata().TrackCount()` reports the area total even when playback is
limited to one track. A physical disc
requires a compatible drive or reader that supplies decrypted SACD sectors.
`sacd.OpenRemote` reads those sectors directly from a compatible SACD
Ripper server on port 2002 (or the port supplied in its address).
Pass the source to Linux `alsa.PlayDSD` with an explicit `hw:`
endpoint and `alsa.DSDNative` or `alsa.DSDOverPCM`. For another bit-perfect
transport, `media.NewDoPReader` produces packed 24-bit DoP words and reports
the carrier rate. The DAC has to accept the selected mode and rate.

To write DSD, see [DSD output](../docs/writing.md#dsd-output).

[THIRD-PARTY.md](../THIRD-PARTY.md) records the DSD sources and fixtures.

Each encoding section below names the container and codec to pass to
`media.NewWriter`. See [Writing audio files](../docs/writing.md) for the call,
the tags and artwork each container writes, and the destination each container
needs.

## FLAC encoding

Pass the `flac` codec with the `flac` container, or with `ogg`, `matroska` or
`mp4`. Use `flac.Codec{}` from
`media/codec/flac`. All of them accept one to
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

Native and Ogg FLAC write standard music tags and custom Vorbis comments,
along with embedded artwork. Use a source
tag with the `vorbis` namespace or an empty namespace for custom comments.
Values such as `TRACKNUMBER=03/12` and
`DISCNUMBER=2/3` keep their original text. The parser reads the combined
total when the corresponding explicit track or disc total is absent.

Seekable native FLAC destinations receive the final sample count, frame
size range, and PCM MD5 checksum in STREAMINFO. For Ogg FLAC and forward-only
native FLAC, `media.WithFrameCount` supplies the sample count when
known. These streams record the frame sizes and checksum as unknown.
BeatGlow reads and writes frames and metadata from
[RFC 9639](https://www.rfc-editor.org/rfc/rfc9639.html). Ogg FLAC uses
[mapping 1.0](https://xiph.org/flac/ogg_mapping.html).

## Ogg Opus encoding

Pass `opus.Codec{}` from `media/codec/opus` with the `ogg` container, or with
`webm` or `matroska`.
The encoder accepts planar float32 PCM at 8, 12, 16, 24, or 48 kHz. It supports
the standard Opus speaker layouts from mono through 7.1 and maps the
input planes by speaker position. Call `Close` to flush encoder delay
and trim the end to the input duration on the 48 kHz Opus clock.

Encoding works with cgo disabled. Metadata is written as Vorbis comments.

## Ogg Vorbis encoding

Pass `vorbis.Codec{}` from `media/codec/vorbis` with the `ogg` container, or
with `webm` or `matroska`.
The encoder accepts planar float32 PCM at the input sample rate and maps
standard
Vorbis speaker layouts from mono through 7.1 by speaker position. It clamps
samples to [-1, 1] and treats NaN as silence. Set `Codec.Quality` from -1 to 10
for VBR encoding. The zero value selects quality 3.

The encoder writes to a forward-only destination with or without a declared
frame count. Call `Close` to drain packets and trim the stream to the exact
input duration. Metadata is written as Vorbis comments.

The pure-Go packet encoder follows the [Vorbis I specification](https://xiph.org/vorbis/doc/Vorbis_I_spec.html).
It uses fixed 1024-sample windows, independent channel coding, and spectral
quantization controlled by the quality setting.

## Matroska and WebM encoding

Pass `matroska.Container{}` or `matroska.WebM{}` from
`media/container/matroska` to `media.NewWriter` to write a single audio track.
The `matroska` container accepts these codecs, and `webm` accepts the ones in
its column.

| Codec | Matroska | WebM |
| --- | --- | --- |
| PCM | `pcm-s16le`, `pcm-s24le`, `pcm-s32le`, big-endian integer PCM, `pcm-f32le`, `pcm-f64le` and `pcm-u8` | |
| FLAC | `flac` | |
| ALAC | `alac` | |
| AAC-LC | `aac.Codec{}` | |
| MP3 | `mp3.Codec{}` | |
| TTA | `tta` | |
| Opus | `opus.Codec{}` | `opus.Codec{}` |
| Vorbis | `vorbis.Codec{}` | `vorbis.Codec{}` |

The compressed codecs use the same PCM formats and layouts as in their other
containers. For PCM, use the conventional unmasked WAVE layout for one to
eight channels. Supported sample formats are unsigned 8-bit, signed 16-,
24-, and 32-bit, and little-endian float32 and float64.

A forward-only output uses an unknown-size Segment and bounded clusters.
A seekable output gets the Segment size and duration when closed. The
writer emits no seek index. Matroska writes its tags with the first packet,
so strict metadata mode reports an unsupported item from the first write or
from `Close` instead of from `NewWriter`.

The Matroska muxer takes complete audio packets with their timestamps,
durations and codec setup, so it can carry streams that the PCM writer does
not encode, such as pre-encoded HE-AAC, AC-3, E-AC-3, TrueHD and DTS read by
a demuxer. The WebM profile accepts Opus and Vorbis.

```sh
ba transcode input.wav output.mka
ba transcode --format matroska/flac input.wav output.mka
ba transcode input.wav output.webm
ba transcode --format webm/vorbis input.wav output.webm
```

The `.mka` and `.mkv` extensions select little-endian integer PCM. The CLI
rounds signed PCM up to a supported depth of 16, 24, or 32 bits. Name a
codec such as `matroska/pcm-s24be` or `matroska/pcm-f32le` to select
another PCM mapping. The `.webm` extension selects Opus, which uses
48 kHz unless you pass `--sample-rate`.

## ALAC encoding

Use the `alac` codec with the `mp4` container and a seekable destination.
The writer produces progressive MP4 and finalizes the sample
table when closed. The `caf` and `matroska` containers also accept ALAC. The MP4 reader also
reads fragmented ALAC files.
BeatGlow implements the ALAC packet stream and its
progressive MP4 container. It accepts signed 16-, 20-, 24-, and 32-bit PCM in the
standard ALAC layouts for one to eight channels. The MP4 muxer writes title,
artist, album, album artist, genre, date, track and disc numbers, and JPEG or
PNG cover art.

`ba transcode input.wav output.m4a` selects ALAC from the extension. `.mp4`
also selects ALAC. Use `--format alac` to select it explicitly. The CLI keeps
supported signed PCM depths and rounds other signed PCM depths up to the next
supported depth.

## AAC-LC encoding

Use `aac.Codec{}` from `media/codec/aac` with the `adts` or `mp4` container,
or with `matroska`. Pass
mono or stereo float32 PCM at an indexed AAC sample rate from 7350 through
96000 Hz.
`BitrateKbps` sets the raw AAC bitrate ceiling. The default allows up to
96 kb/s per channel, subject to the AAC frame size limit. The encoder
uses long windows and varies the quantization by scalefactor band.

ADTS writes to any `io.Writer` and supports optional ID3v2.4 metadata.
Its decoded timeline includes 1024 samples of encoder priming and any
final packet padding. Progressive MP4 requires a seekable destination.
It writes the original sample range in an edit list and stores metadata
in iTunes atoms.

```sh
ba transcode input.wav output.aac
ba transcode --format mp4/aac input.wav output.m4a
```

## MP3 encoding

Use `mp3.Codec{}` from `media/codec/mp3` with the `mp3` container. The
encoder accepts normalized planar float32 PCM in [-1, 1] at 44.1 or 48 kHz with
`audio.MonoLayout` or `audio.StereoLayout`. The default bitrate is
192 kb/s. Set `BitrateKbps` to a listed MPEG-1 Layer III bitrate.

Use `media.WithFrameCount` with the positive input sample count per
channel to write to any `io.Writer`. Unknown-length output requires a
seekable writer so `Close` can update the Info frame. Call `Close` to
flush the audio and finalize the delay and padding fields used for gapless
playback. The writer writes ID3v2.4 tags and artwork.

## Reading format and metadata

`media.Probe` identifies an input and describes its streams without decoding.
The `media.Info` it returns names the innermost container, lists each
`media.Stream` with its codec, native sample rate and format, and carries the
file-level `tag.Metadata`. A seekable input is left at its starting
position. A forward-only input is consumed, and probing buffers up to 64 KiB of
it first. Probing needs the container and codec packages the input uses, so
import them or the bundles. For Matroska and WebM, the
probe uses track metadata before the first cluster. The separately declared
OutputSamplingFrequency and the decoded PCM rate can differ. For DSF and
uncompressed DSDIFF, the stream's rate is the one-bit rate in Hz.

`Reader.Metadata()` returns the same kind of `tag.Metadata` snapshot for an
open reader, and `media.WithMetadata(reader.Metadata())` copies it to a
writer.

MP3 reads leading ID3v2 tags. The `id3` container reads leading ID3v2 tags in front of any file container
and is registered by `media/container/all`. The AAC, AC-3, AIFF, APE, ASF,
DSDIFF, DSF, DTS, FLAC, MP3, TTA, TrueHD, WAVE and WavPack container packages
import it themselves. CAF, Matroska, MP4, Ogg, SACD and audio CD do not, so
import `media/container/id3` for a leading tag in front of those.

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
[`ExampleNewReader_metadata`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-NewReader-Metadata)
reads tags and counts artwork.

On forward-only inputs, readers retain leading ID3 artwork and FLAC picture
blocks as they pass through the stream. An artwork snapshot can be reopened
after the reader and stream close. Leading ID3 tags over 16 MiB are skipped unread on forward-only input. FLAC comments and artwork share a 64 MiB metadata budget. Blocks past it are left out, and skipped blocks such as padding do not count.

A reader exposes an initial `tag.Metadata` snapshot via `Metadata()`. Call
`TakeMetadataUpdates()` on the decoding goroutine to drain `tag.Update` values through
the output already read. A successful seek replaces the pending updates
with a snapshot at the new frame. Forward-only WAVE playback reports the
tags before its audio data chunk.

For an HTTP body, pass the parsed ICY metadata interval and optional station
name in `media.WithICY(interval, stationName)`. The reader strips the metadata records
as input arrives and delivers title changes at the following decoded block
boundary. ICY positions are approximate. HTTP requests and input ownership
stay with the caller. Progressive MP4 still requires a seekable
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
| FLAC v1.5.0, stereo 16-bit at 48 kHz | 6.472 to 3.752 ms (42% lower) | 8.810 to 6.565 ms (25% lower) | 191,048 to 75,164 |
| ALAC v1.0.0-rc3, stereo 16-bit at 48 kHz | 8.587 to 7.199 ms (16% lower) | 14.602 to 12.628 ms (14% lower) | 173,992 to 98,088 |
| MP3 v0.4.0, stereo at 44.1 kHz, 128 kb/s | 8.845 to 8.527 ms (4% lower) | 14.285 to 13.730 ms (4% lower) | 126,505 to 65,712 |
| MP3, mono at 22.05 kHz, 48 kb/s | 3.926 to 3.795 ms (3% lower) | 6.597 to 6.309 ms (4% lower) | 119,145 to 65,712 |
| [WAVE v1.1.2](https://github.com/tphakala/go-wav/tree/beb60def69fe22f168e330df4d29d6cb3d855292), stereo 16-bit at 48 kHz | 234 to 190 us (19% lower) | 445 to 344 us (23% lower) | 165,120 to 103,640 |
| WAVE, 5.1 24-bit at 96 kHz | 3.307 to 2.530 ms (23% lower) | 6.674 to 4.850 ms (27% lower) | 148,760 to 87,256 |
| WAVE, stereo float32 at 48 kHz | 496 to 429 us (14% lower) | 1,011 to 756 us (25% lower) | 132,360 to 70,872 |
| M4A v0.8.0, progressive AAC-LC | 11.90 to 11.77 us (1% lower) | 23.06 to 23.32 us (1% higher) | 81,504 to 81,464 |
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
