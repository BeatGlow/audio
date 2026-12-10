# Writing audio files

`media.NewWriter` encodes typed, planar PCM and stores it in a container. The
caller passes a container value, a codec value, the exact PCM format and any
options. The writer implements `audio.Sink[T]`, so a reader, a mixer or your
own loop can feed it. WAVE, AIFF and every other container use the same PCM
input contract.

```go
func NewWriter[T audio.Sample](ctx context.Context, w io.Writer,
    c media.MuxContainer, codec media.EncodeCodec, pcm audio.Format,
    o ...media.WriterOption) (*media.Writer[T], error)

func (w *Writer[T]) PCMFormat() audio.Format
func (w *Writer[T]) WriteFrames(src audio.Buffer[T]) (int, error)
func (w *Writer[T]) Close() error
func (w *Writer[T]) Abort() error

func WithFrameCount(frames int64) WriterOption
func WithMetadata(metadata tag.Metadata) WriterOption
func WithStrictMetadata() WriterOption
```

Containers and codecs are values. A container value can carry settings, such
as `wave.Container{Signature: wave.RF64}`, and so can a codec value, such as
`dsd.Codec{Multiple: 256}`, `aac.Codec{BitrateKbps: 128}`, `mp3.Codec{BitrateKbps:
192}` or `vorbis.Codec{Quality: 5}`. Codecs without settings, such as `flac.Codec{}`,
`alac.Codec{}` and `ima4.Codec{}`, are the zero value. For PCM and G.711, look
the codec up by ID with `media.LookupCodec` and assert `media.EncodeCodec`. The
container and codec packages register themselves on import, so import the
formats you write, or `media/all` for every built-in format.

To add a container or a codec of your own, see [Extending media](extending.md).

## A first file

This writes a stereo WAVE file from two slices. With the frame count declared
the destination can be any `io.Writer`. The runnable version is
[`ExampleNewWriter`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-NewWriter).

```go
    format := audio.Format{
        RateHz:   48000,
        Layout:   audio.StereoLayout,
        Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
    }

    // A WAVE file holds PCM or G.711. CodecFor picks the PCM codec that
    // stores this encoding.
    container := wave.Container{}
    id, err := container.CodecFor(format.Encoding)
    if err != nil {
        panic(err)
    }
    registered, ok := media.LookupCodec(id)
    if !ok {
        panic("codec is not registered")
    }

    // With a declared frame count the destination need not seek.
    var output bytes.Buffer
    writer, err := media.NewWriter[int16](ctx, &output, container, registered.(media.EncodeCodec), format,
        media.WithFrameCount(int64(len(left))))
```

## PCM buffers

`Writer[T]` satisfies `audio.Sink[T]`. `T` selects the PCM storage type on both
sides of a reader-to-writer pipeline. A `media.Reader[T]` fills `audio.Buffer[T]`
through `ReadFrames` or lends one through `NextBlock`. A `Writer[T]` reads the
same `audio.Buffer[T]` through `WriteFrames`. Use one plane per channel in
`PCMFormat().Layout` order. Counts are frames per channel.

`pcm` declares the exact input format, including valid bits. The writer's
`PCMFormat()` returns a copy. Use the source format when the codec accepts it.
`audio.Encoding` describes the PCM representation within that format, and `T`
must be able to carry it: signed 24-bit PCM can pass in `audio.Buffer[int32]`
with its 24 valid bits preserved, and a codec that takes float32 needs
`audio.Buffer[float32]`. Apply `audio.ConvertSource`, `audio.ResampleSource` or
`audio.MapChannels` upstream when the source needs adaptation. The container's
mapping can reorder channels for its file, and the writer does that before the
encoder sees them. The codec owns the packing of samples.

The codec decides the PCM encoding it accepts:

| Codec | Input encoding | Channels |
| --- | --- | --- |
| `pcm-u8` | Unsigned 8-bit | By container |
| `pcm-s8`, `pcm-s16le`, `pcm-s16be`, `pcm-s24le`, `pcm-s24be`, `pcm-s32le`, `pcm-s32be` | Signed, with up to the stored width in valid bits | By container |
| `pcm-f32le`, `pcm-f32be`, `pcm-f64le`, `pcm-f64be` | Float of the stored width | By container |
| `alaw`, `mulaw`, `ima4` | Signed 16-bit | By container |
| `flac` | Signed, 8 to 32 bits | 1 to 8 |
| `alac` | Signed 16-, 20-, 24- or 32-bit | 1 to 8 |
| `tta` | Signed 8-, 16- or 24-bit | 1 to 8 |
| `mp3` | Float32 in [-1, 1], 44.1 or 48 kHz | Mono or stereo |
| `aac` | Float32, indexed AAC rates from 7350 to 96000 Hz | Mono or stereo |
| `opus` | Float32, 8, 12, 16, 24 or 48 kHz | 1 to 8, standard Opus layouts |
| `vorbis` | Float32, any rate | 1 to 8, standard Vorbis layouts |
| `dsd` | Signed, unsigned or float PCM, at a rate that divides the DSD rate | 1 to 6 |

`ba transcode` reads its source as the type each codec needs and converts the
depth: `ba transcode --help` lists the containers and the codecs each accepts.

## Writing WAVE and AIFF

WAVE and AIFF hold uncompressed PCM, G.711 and, in AIFF-C and CAF, IMA4. The
PCM codec IDs name the sample type, the stored width and the byte order. A
signed integer sample keeps its valid bits left-justified in the stored width,
so 24 valid bits in 32-bit storage is `pcm-s32le` with a 24-bit encoding.

For WAVE, `wave.Container{}` writes little-endian PCM from unsigned 8-bit to
signed 32-bit, and IEEE float32 and float64. `CodecFor` picks the narrowest codec
that holds the valid bits, at least 16 bits for signed samples. Set
`ContainerBits` to choose a wider integer container, such as 32 bits for 24
valid bits, and the container then accepts only the PCM codecs of that width.
WAVEFORMATEXTENSIBLE describes the valid bits and the speaker mask. The writer
stores named speakers in mask order, regardless of their input plane order.
`alaw` and `mulaw` compress signed 16-bit input into 8-bit G.711 samples.
[WAVE format references](../media/container/wave/FORMAT.md).

WAVE defaults to RIFF and switches to RF64 when the file needs 64-bit sizes.
With an unknown frame count it reserves a `JUNK` chunk for that switch. Set
`Signature` to `wave.RF64` or `wave.BW64` to start in a 64-bit container, or to
`wave.RIFF` to enforce the classic size limit. The `ba transcode` formats `rf64`
and `bw64` are `wave.Container` values with those signatures.

AIFF has three writing containers, because AIFF-C names its sample encoding
with a compression code that a codec ID alone does not always pick:

| Container | Codecs | File |
| --- | --- | --- |
| `aiff.Container{}` | `pcm-s8`, `pcm-s16be`, `pcm-s24be`, `pcm-s32be` | AIFF with signed big-endian PCM from 1 to 32 bits |
| `aiff.AIFC` | The AIFF codecs, `pcm-s16le`, `pcm-f32be`, `pcm-f64be`, `alaw`, `mulaw`, `ima4` | AIFF-C. The code is `NONE` for big-endian PCM, `sowt` for `pcm-s16le`, `fl32`, `fl64`, `alaw`, `ulaw` or `ima4`. |
| `aiff.AIFCTwos` | `pcm-s16be` | AIFF-C with the `twos` code |

AIFF and AIFF-C describe wider layouts with a `CHAN` chunk, in input plane
order. [Apple AIFF-C specification](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/AIFF/Docs/AIFF-C.9.26.91.pdf),
[Apple channel descriptions](https://developer.apple.com/library/archive/documentation/MusicAudio/Reference/CAFSpec/CAF_spec/CAF_spec.html).

IMA4 writes one packet per channel for every 64 input frames. The encoder fills
the final group with zero PCM samples and records the padding as a trim on the
last packet. CAF stores the valid frame count, so readers trim the padding.
AIFF-C has no field for it, so AIFF readers return the padding as silence. [ITU-T G.711](https://www.itu.int/rec/T-REC-G.711-198811-I/en),
[Apple IMA4 packet layout](https://developer.apple.com/library/archive/technotes/tn/tn1081.html),
[IMA ADPCM recommended practices](https://www.cs.columbia.edu/~hgs/audio/dvi/IMA_ADPCM.pdf).

WAVE and AIFF embed ID3v2.4 for title, artists, album, album artists, genres,
date, and track and disc numbers and totals. They also write original encoded
artwork with an `image/*` MIME type and a front cover, back cover or other
role. The ID3 block can hold up to 16 MiB of text and images combined. Strict
metadata rejects unsupported fields and artwork.

With a declared frame count, WAVE and AIFF write to any `io.Writer`. The frame
count is the length of one plane. With an unknown count, use an
`io.WriteSeeker`: `Close` patches the sizes and frame counts in the header, and
`NewWriter` fails with `media.ErrSeekRequired` if the destination cannot seek.

## Writing other PCM and lossless formats

Use the same call with another container and codec. Settings that belong to
the file go in the container value, and settings that belong to the encoding
go in the codec value.

- FLAC: `flac` in the `flac` container, or in `ogg`, `matroska` or `mp4`. It
  accepts one to eight channels of signed PCM at every depth from 8 through 32
  bits. Assigned speakers are written in WAVE mask order, followed by
  discrete channels in their input order. A zero mask signals fully discrete
  audio. For mixed or fully discrete layouts, the `BEATGLOW_CHANNEL_LAYOUT`
  Vorbis comment stores the original order and custom labels when needed, and
  the FLAC reader restores the layout. See [FLAC encoding](../media/README.md#flac-encoding).
- ALAC: `alac` in `mp4`, `caf` or `matroska`. See
  [ALAC encoding](../media/README.md#alac-encoding).
- TTA: `tta` in the `tta` container or in `matroska`.
- MP3: `mp3.Codec{}` in the `mp3` container, for MPEG-1 Layer III at a constant
  bitrate. It accepts mono and stereo at 44.1 or 48 kHz. Declare the frame
  count with `media.WithFrameCount` for forward-only output. A seekable
  destination can accept an unknown count. `Close` flushes the analysis history
  and writes the delay and padding information for gapless playback. See
  [MP3 encoding](../media/README.md#mp3-encoding).
- AAC-LC: `aac.Codec{BitrateKbps: n}` in `adts`, `mp4` or `matroska`. See
  [AAC-LC encoding](../media/README.md#aac-lc-encoding).
- Opus and Vorbis: `opus.Codec{}` and `vorbis.Codec{Quality: q}` in `ogg`, and
  both in `webm` and `matroska`. See [Ogg Opus encoding](../media/README.md#ogg-opus-encoding),
  [Ogg Vorbis encoding](../media/README.md#ogg-vorbis-encoding) and
  [Matroska and WebM encoding](../media/README.md#matroska-and-webm-encoding).

## DSD output

`media.NewWriter` takes PCM. The `dsd` codec converts it to one-bit DSD with a
second-order delta-sigma modulator, and the `dsf` container stores it. Set
`dsd.Codec{Multiple: 64}` for DSD64, or 128, 256, 512 or 1024. The rate is a
multiple of 44.1 or 48 kHz, and the writer takes the family from the PCM rate,
which must divide the DSD rate. The codec accepts one to six channels.

`dsf.Container` needs the frame count to write its header first. Without
`media.WithFrameCount` it needs a destination that can seek, and rewrites the
header at `Close`. DSF stores no tags, so strict metadata fails with
`media.ErrUnsupportedOption` when there is any.

Native one-bit audio stays outside the PCM path. A demuxer yields packed,
channel-interleaved DSD bytes with the earliest bit in the most significant
bit, which is the `media.DSDSource` layout. `media.NewDSDSource` reads that
from a demuxer, expanding DST on the way, and feeds `media.NewDoPReader` and
ALSA DSD playback. See [DSD decoding and playback](../media/README.md#dsd-decoding-and-playback).

## Writing from a reader

When the source is a `media.Reader`, pass its `PCMFormat()` to `NewWriter` if
the destination accepts it. Consume each borrowed `NextBlock()` before the next
read, seek or close. When you use `ReadFrames` with a reusable buffer, write
only the prefix the call returned in each plane. A read can return valid frames
together with `io.EOF`, so write that prefix before you close. Abort after a
source error other than `io.EOF`. The reader also reports the metadata of the
source, and `media.WithMetadata(reader.Metadata())` copies the tags and
artwork the output format can represent.
[`ExampleNewWriter_transcode`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-NewWriter-Transcode)
reads FLAC and writes WAVE:

```go
    // Write what the reader produces, in the format it reports. The reader
    // knows its length, so the output needs no seeking.
    format := reader.PCMFormat()
    frames, _ := reader.(audio.FrameCounter).FrameCount()
    container := wave.Container{}
    id, err := container.CodecFor(format.Encoding)
    if err != nil {
        panic(err)
    }
    registered, _ := media.LookupCodec(id)

    var output bytes.Buffer
    writer, err := media.NewWriter[int32](ctx, &output, container, registered.(media.EncodeCodec), format,
        media.WithFrameCount(frames),
        media.WithMetadata(reader.Metadata()), // Keep the reader open until NewWriter returns.
    )
    if err != nil {
        panic(err)
    }

    for {
        block, err := reader.NextBlock() // Borrowed until the next read.
        if err == io.EOF {
            break
        }
        if err != nil {
            _ = writer.Abort()
            panic(err)
        }
        for rest := slices.Clone(block); rest.Frames() > 0; {
            n, err := writer.WriteFrames(rest)
            if err != nil {
                _ = writer.Abort()
                panic(err)
            }
            for ch := range rest {
                rest[ch] = rest[ch][n:]
            }
        }
    }
    if err := writer.Close(); err != nil {
        panic(err)
    }
```

## PCM writes and the stream lifecycle

- `WriteFrames` requires exactly the configured number of planes, all the same
  length. The writer validates the shape and the frame-count limit before it
  accepts any PCM from the call. A correctly shaped zero-frame write returns
  `(0, nil)` while the writer is open and its context is active.
- The return count measures the prefix accepted per channel. A positive count
  with a nil error permits retrying the unwritten suffix. `WriteFrames` treats
  the buffer as read-only, so the caller can reuse it immediately after the
  call. Codecs that retain samples copy them into bounded buffers.
- Integer sample ranges are validated against the valid bits in bounded
  batches. On an out-of-range value the writer returns `audio.ErrFormat` with
  the count accepted from earlier batches. Correct the unaccepted suffix before
  retrying. Float codecs document which values they accept and how they treat
  NaN and values outside [-1, 1].
- `media.WithFrameCount` promises an exact number of input frames. Omitting it
  means an unknown length. Zero explicitly permits an empty stream if the
  container and codec support one. A write over the remaining count returns
  `media.ErrFrameCount` with zero accepted. Closing an underfilled stream
  returns `media.ErrFrameCount` and releases it without finalizing. Codec delay
  and padding never count toward the promised input length.
- Invalid PCM supplied to a write, and writes over the promised count, leave
  the writer open. Destination, codec and observed context errors are terminal.
  The writer stores the terminal error, releases its resources and returns the
  stored error on later writes and `Close`. A short byte write with a nil error
  becomes `io.ErrShortWrite`. A codec count outside the offered range, or zero
  progress on nonempty input (`io.ErrNoProgress`), is a terminal error.

Serialize calls on one writer. The opening context applies for the lifetime of
the stream. The writer checks it before opening, between bounded batches, and
before destination writes and seeks. A nil context returns
`audio.ErrNilContext`. A plain `io.Writer` may block inside a call, and the
caller controls how its transport unblocks.

| Operation | Result |
| --- | --- |
| `Close` on an open writer | Check context and frame count, flush the encoder, finish the container with the encoder's final stream and release resources. Return any finalization and cleanup errors. |
| `Abort` on an open writer | Release the encoder and abort the muxer without finishing the file. Return the cleanup result. |
| `Close` after `Abort` | Return `media.ErrAborted`, joined with any cleanup error. |
| `Close` after completion or failure | Return the stored close or failure result. |
| `Abort` after any terminal result | Return the stored cleanup result. |
| `WriteFrames` after completion or an explicit abort | Return zero and `io.ErrClosedPipe`. |
| `WriteFrames` after a failure | Return zero and the stored failure. |

The caller owns the destination and must check `Close` before publishing the
output. `Abort`, a failed constructor or any terminal error can leave bytes in
the destination. A file caller that needs atomic publication writes to a
temporary file and renames it after both the writer and the file close
successfully.

## Destinations, options and errors

A seekable destination starts at the writer's current position. Patch offsets
are relative to that position, and a successful `Close` leaves the destination
immediately after the encoded stream. A container that patches earlier bytes
needs a destination that can overwrite them, so opening a file in append mode
is unsuitable. The caller handles truncation, outer buffering, file sync and
file close.

Options apply in argument order, and the last value wins for a repeated frame
count or metadata option. A nil option, nil container, nil codec or negative
count fails before any output. The container and codec validate their settings,
and copy any configuration the stream needs after `NewWriter` returns.

| Error matched with `errors.Is` | Meaning |
| --- | --- |
| `audio.ErrFormat` | PCM metadata, layout, sample values or plane shape are invalid or unsupported. |
| `media.ErrUnsupported` | The container does not hold the codec, or the codec cannot encode this input. |
| `media.ErrSeekRequired` | This configuration needs a seekable destination and the writer lacks working seeks. |
| `media.ErrFrameCount` | The frame count is invalid, unsupported or violates the declared length. |
| `media.ErrUnsupportedOption` | The container or codec cannot apply a setting, or a metadata item required by strict mode. |
| `media.ErrAborted` | The caller aborted the stream before attempting to close it. |

Wrap errors with the package and operation when that adds context. Preserve
destination, seek and cancellation errors for `errors.Is`, including when cleanup
adds a second error.

## Tags and artwork

Use `tag.NewMetadata` to build the snapshot you pass to `media.WithMetadata`.
For new text tags, supply the canonical `Key` and one or more `Values` in each
`tag.SourceTag`. The container maps those keys to its own tag names. `Namespace`
and `Name` can be empty for canonical fields. For text alone, call
`tag.NewMetadata(fields, nil)`.

```go
func releaseMetadata(coverJPEG []byte) tag.Metadata {
    fields := []tag.SourceTag{
        {Key: tag.Title, Values: []string{"Night Flight"}},
        {Key: tag.Artists, Values: []string{"Pine Radio", "Mara Vale"}},
        {Key: tag.Album, Values: []string{"After Hours"}},
    }

    var artwork []tag.Artwork
    if len(coverJPEG) > 0 {
        cover := tag.NewArtwork("image/jpeg", tag.ArtworkFront,
            "Front cover", int64(len(coverJPEG)),
            func(context.Context) (io.ReadCloser, error) {
                return io.NopCloser(bytes.NewReader(coverJPEG)), nil
            })
        artwork = append(artwork, cover)
    }
    return tag.NewMetadata(fields, artwork)
}
```

Pass the result when you open a container that supports those tags and
artwork. For example, write native FLAC with signed PCM in `audio.Buffer[int32]`
([`ExampleWithMetadata`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-WithMetadata)):

```go
    w, err := media.NewWriter[int32](ctx, &dst, flac.Container{}, codec.Codec{}, pcm,
        media.WithMetadata(releaseMetadata(coverJPEG)))
```

For a JPEG on disk, the artwork opener can return `os.Open(path)`. Each call
returns a fresh reader positioned at the start. Set `Size` to the encoded byte
count. The writer opens, reads and closes each selected image while it opens:
the metadata is applied by `NewWriter` for most containers, and Matroska writes
its tags with the first packet. Keep the bytes or the file readable until that
call returns.

Prepare the cover with image tooling before you construct `tag.Artwork` if it
needs resizing or conversion to an accepted MIME type. Pass the prepared image's
actual MIME type and encoded byte count. The writer can inspect the image
header to validate dimensions or populate container fields, and embeds the
supplied image bytes as they are.

For a transcode, pass `media.WithMetadata(reader.Metadata())`. The writer copies
the tags and artwork its output format can represent. Keep the reader's input
open through `NewWriter` for file-backed images.

The containers store metadata as follows:

| Container | Tags | Artwork |
| --- | --- | --- |
| `wave`, `aiff`, `aifc`, `adts`, `mp3`, `tta` | ID3v2.4 | Yes |
| `flac`, and `ogg` with `flac` | Vorbis comments | Yes |
| `ogg` with `opus` or `vorbis` | Vorbis comments | Yes, as `METADATA_BLOCK_PICTURE` fields |
| `mp4` | iTunes atoms | JPEG and PNG covers |
| `matroska`, `webm` | Container tags: title, artists, album, album artists, genres, date, track and disc number | No |
| `caf` | `info` strings | No |
| `dsf` | None | No |

### Unsupported metadata

By default the writer skips unsupported keys and artwork with an unsupported
role or MIME type. For example, if the container supports `tag.Title` and has
no mapping for `tag.Station`, the title is written and the station is omitted.
Artwork selected for writing must fit the format's limits. An oversized image,
invalid image data, or a failure to open or read a selected image fails the
write.

For canonical keys, `Metadata.Values` selects the values to write when the same
key occurs at several scopes. Keys with no selected values are omitted. A
native-only `tag.Unknown` field with a value needs a mapping for its namespace
and name, and the default is to skip native fields with none.

Add `media.WithStrictMetadata()` to require support for every nonempty tag and
artwork item. A missing mapping, or an unsupported artwork role or MIME type,
then fails with an error that matches `media.ErrUnsupportedOption` and names the
canonical key, the native namespace and name, or the artwork role or MIME type
that cannot be written. Most containers report it from `NewWriter`, before they
write output. Matroska reports it from the first write or from `Close`, because
it writes its tags with the first packet.

## Output modes by container

Each container has its own rules for the destination. A mode that needs the
presentation length in its first headers needs `media.WithFrameCount`.

| Container | Destination |
| --- | --- |
| `wave`, `aiff`, `aifc`, `aifc-twos` | Any writer with a declared frame count. Otherwise a seekable writer, so `Close` can patch the sizes. |
| `caf` | A seekable writer gets a data chunk patched at `Close`. A forward-only writer streams fixed-size formats, with an exact size when the frame count is declared. ALAC packets vary in size and the packet table must come first, so a forward-only writer holds ALAC in memory until `Close`. |
| `flac` | Any writer. A seekable writer gets the final STREAMINFO with the length, frame sizes and MD5 checksum. A forward-only writer keeps the STREAMINFO it started with, which has the declared length and no checksum. |
| `ogg` | Any writer. Opus and Vorbis write exact end positions, and the encoder's delay and padding stay out of the presented frame count. |
| `mp4` | A seekable writer. Progressive MP4 writes the media data first and the movie box at the end. `aac`, `alac` and `flac`. |
| `matroska`, `webm` | Any writer. A seekable writer gets the final segment size and duration. Other writers get an unknown-size segment and bounded clusters of up to one second. |
| `mp3` | A seekable writer, which gets the Info frame patched at `Close`, or any writer with a declared frame count. |
| `adts` | Any writer. |
| `tta` | A seekable writer with a declared frame count streams the frames. Otherwise the container holds the encoded frames in memory until `Close`, because the seek table comes first. |
| `dsf` | Any writer with a declared frame count. Otherwise a seekable writer. |

[Ogg FLAC mapping](https://www.rfc-editor.org/rfc/rfc9639.html#section-10.1),
[Ogg Opus timing](https://www.rfc-editor.org/rfc/rfc7845.html#section-4),
[Ogg Vorbis mapping](https://xiph.org/vorbis/doc/Vorbis_I_spec.html),
[Matroska codec mappings](https://www.matroska.org/technical/codec_specs.html),
[Matroska elements](https://www.matroska.org/technical/elements.html),
[WebM container guidelines](https://www.webmproject.org/docs/container/).

For the output formats `ba transcode` offers, the extension aliases and the
default codec of each container, see `ba transcode --help`.
