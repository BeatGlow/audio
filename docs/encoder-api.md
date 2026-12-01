# Audio encoder API proposal

Put encoding in `audio` alongside `NewDecoder` and `NewRawSink`. An encoder
accepts typed, planar PCM through `audio.Sink[T]` and writes one complete
audio stream to an `io.Writer`. The caller passes a codec value that specifies
the container and codec. WAVE and AIFF use the same PCM input contract.

## Public API

```go
type EncoderSpec interface {
    OpenEncoder(context.Context, io.Writer, EncodeConfig) (EncodeBackend, error)
}

type Encoder[T Sample] struct { /* private state */ }

func NewEncoder[T Sample](ctx context.Context, w io.Writer, codec EncoderSpec,
    pcm Format, options ...EncodeOption) (*Encoder[T], error)
func (e *Encoder[T]) PCMFormat() Format
func (e *Encoder[T]) WriteFrames(src Buffer[T]) (int, error)
func (e *Encoder[T]) Close() error
func (e *Encoder[T]) Abort() error

type EncodeOption func(*EncodeConfig) error

func WithEncodeFrameCount(frames int64) EncodeOption
func WithEncodeMetadata(metadata tag.Metadata) EncodeOption
func WithStrictEncodeMetadata() EncodeOption
```

Codec packages implement `audio.EncoderSpec` using types such as `wave.PCM`
and `opus.Ogg`. The concrete value carries codec settings and opens a fresh
encoder for the destination. `audio.NewEncoder` calls it directly and
provides the typed PCM sink and stream lifecycle.

Import the codec packages to discover their default encoder profiles through
`audio.RegisteredEncoders()`. Each registration has a name, an
`OpenEncoder` that implements `audio.EncoderSpec`, and the profile's known
output extensions. Applications choose how to resolve extensions shared by
multiple profiles. Register a profile with `audio.Register`.

## PCM buffers

`Encoder[T]` satisfies `Sink[T]` and `io.Closer`. `T` selects the PCM storage
type on both sides of a decoder-to-encoder pipeline. A `Decoder[T]` fills
`Buffer[T]` through `ReadFrames` or lends one through `NextBlock`. An
`Encoder[T]` reads the same `Buffer[T]` through `WriteFrames`. Use one plane
per channel in `PCMFormat().Layout` order. Counts are frames per channel.

`pcm` declares the exact input format, including valid bits. The encoder's
`PCMFormat()` returns a copy. Use the source format when the codec accepts it.
`audio.Encoding` describes the PCM representation within that format.
Signed 24-bit PCM can pass in `Buffer[int32]` with its 24 valid bits
preserved. Apply `ConvertSource`, `ResampleSource` or `MapChannels` upstream
when the source needs adaptation.
A backend may reorder channels for its container and must preserve their
meaning. The backend owns container-specific sample packing.

## Writing WAVE and AIFF

Pass `wave.PCM{}` to write little-endian WAVE. It accepts unsigned PCM
up to 8 bits, signed PCM up to 32 bits, and IEEE float32 or float64.
Set `ContainerBits` to choose a wider integer container, such as 24 valid
bits in 32-bit storage. WAVEFORMATEXTENSIBLE describes the valid bits and
speaker mask. The encoder interleaves named speakers in mask order,
regardless of their input plane order. `wave.ALaw{}` and `wave.MuLaw{}`
compress signed 16-bit input into 8-bit G.711 samples.
[WAVE format references](../codec/wave/FORMAT.md).

WAVE defaults to RIFF and switches to RF64 when the file needs 64-bit
sizes. With an unknown count it reserves a `JUNK` chunk for that switch.
Set `Container` to `wave.RF64` or `wave.BW64` to start in a 64-bit
container, or to `wave.RIFF` to enforce the classic size limit.

Pass `aiff.PCM{}` for signed big-endian AIFF from 1 to 32 bits. Samples
occupy whole bytes with their valid bits left-justified.
`aiff.AIFC{}` selects `NONE`, `fl32`, or `fl64` based on the input.
Its `Compression` field also accepts `aiff.Twos` and `aiff.Sowt` for
16-bit big- and little-endian PCM respectively. AIFF and AIFF-C use
`CHAN` to describe wider layouts in input plane order.
[Apple AIFF-C specification](https://www.mmsp.ece.mcgill.ca/Documents/AudioFormats/AIFF/Docs/AIFF-C.9.26.91.pdf),
[Apple channel descriptions](https://developer.apple.com/library/archive/documentation/MusicAudio/Reference/CAFSpec/CAF_spec/CAF_spec.html).

Set `Compression` to `aiff.ALaw`, `aiff.MuLaw`, or `aiff.IMA4` to compress
signed 16-bit PCM. IMA4 writes one packet per channel for every 64 input
frames. The encoder fills the final group with zero PCM samples if needed. Decoders
report the full packet duration, including the padding.
[ITU-T G.711](https://www.itu.int/rec/T-REC-G.711-198811-I/en),
[Apple IMA4 packet layout](https://developer.apple.com/library/archive/technotes/tn/tn1081.html),
[IMA ADPCM recommended practices](https://www.cs.columbia.edu/~hgs/audio/dvi/IMA_ADPCM.pdf).

WAVE and AIFF embed ID3v2.4 for title, artists, album, album artists,
genres, date, and track and disc numbers and totals. They also write
original encoded artwork with an `image/*` MIME type and front cover,
back cover, or other role. The ID3 block can hold up to 16 MiB of text and
images combined. Strict metadata rejects unsupported fields and artwork.
The shared ID3 writer in `tag/id3/encode` uses these same encoder options.

With an exact `WithEncodeFrameCount`, these encoders write to any
`io.Writer`. The frame count is the length of one plane. With an unknown
count, use an `io.WriteSeeker`. `Close` patches the sizes and frame
counts in the header.

For example, with `codec/wave` and `codec/aiff` imported as `wave` and `aiff`,
the two calls can share one buffer writer.

```go
func writeStereoPCM16(ctx context.Context, dst io.Writer, codec audio.EncoderSpec,
    rateHz int, left, right []int16) error {
    if len(left) != len(right) {
        return audio.ErrFormat
    }
    pcm := audio.Format{
        RateHz: rateHz,
        Layout: audio.StereoLayout,
        Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
    }
    enc, err := audio.NewEncoder[int16](ctx, dst, codec, pcm,
        audio.WithEncodeFrameCount(int64(len(left))))
    if err != nil {
        return err
    }

    for written := 0; written < len(left); {
        n, err := enc.WriteFrames(audio.Buffer[int16]{left[written:], right[written:]})
        if err != nil {
            return errors.Join(err, enc.Abort())
        }
        written += n
    }
    return enc.Close()
}
```

```go
err := writeStereoPCM16(ctx, waveDst, wave.PCM{}, 48000, left, right)
```

```go
err := writeStereoPCM16(ctx, aiffDst, aiff.PCM{}, 48000, left, right)
```

When the source is a decoder, pass its `PCMFormat()` to `NewEncoder` if the
destination accepts it. Consume each borrowed `NextBlock()` before the next
decoder read, seek or close. When using `ReadFrames` with a reusable buffer,
write only the prefix returned in each plane. A read can return valid frames
with `io.EOF`. Write that prefix before closing. Abort after a non-EOF
source error.

## Writing MP3

Use `mp3.CBR{}` with `audio.NewEncoder[float32]` for MPEG-1 Layer III CBR.
The encoder accepts mono and stereo at 44.1 or 48 kHz. Pass
`audio.WithEncodeFrameCount` with a positive PCM frame count for
forward-only output. A seekable destination can accept an unknown count.
Closing the encoder flushes the analysis history and writes the delay and
padding information. [MP3 encoder options](../codec/README.md#mp3-encoding).

## DSD input and output

`NewEncoder[T]` describes the encoder's input. It can accept PCM from a DSD
decoder, or feed a backend that converts PCM to one-bit DSD internally.
The backend owns that conversion and the output container.

The DSD draft represents native input as a `DSDSource` with `DSDFormat`.
The bytes are channel-interleaved and each byte starts with its most
significant bit. The format counts one-bit samples per channel, so its exact
sample count identifies the valid bits in a partial final byte. A native DSD
writer can consume `DSDSource` directly and use that count and channel order
when writing DSF or DSDIFF. `Buffer[uint8]` in the PCM path carries one
numeric PCM sample per byte. [DSD draft](https://git.maze.io/beatglow/audio/pulls/48).

## PCM writes and the stream lifecycle

- `WriteFrames` requires exactly the configured number of planes, all the
  same length. Validate the shape and frame-count limit before accepting any
  PCM from the call. A correctly shaped zero-frame write returns `(0, nil)`
  while the encoder is open and its context is active.
- The return count measures the prefix accepted per channel, including any
  frames copied into codec buffers. A positive count with a nil error permits
  retrying the unwritten suffix. An encoder may return a positive count with
  an error. `WriteFrames` treats the buffer as read-only. The caller can
  reuse it immediately after the call. Backends that retain samples copy them
  into bounded buffers.
- Validate integer sample ranges against the valid bits in bounded batches.
  On an out-of-range value, return `ErrFormat` with the count accepted from
  earlier batches. Correct the unaccepted suffix before retrying. Float
  backends document which values they accept and how they handle them. A
  lossless float backend must preserve the accepted values and retain their
  IEEE bit patterns if it claims bit-exact output.
- `WithEncodeFrameCount` promises an exact number of input frames. Omitting
  it means unknown length. Zero explicitly permits an empty stream if the
  backend supports one. A write over the remaining count returns
  `ErrEncodeFrameCount` with zero accepted. Closing an underfilled stream
  returns `ErrEncodeFrameCount` and releases it without finalizing. Codec
  delay and padding never count toward the promised input length.
- Invalid PCM supplied to a write and writes over the promised count leave
  the encoder open. Writer, codec and observed context errors are terminal.
  The encoder saves the terminal error, releases its resources and returns
  the saved error on later writes and `Close`. Short byte writes with a nil
  error become `io.ErrShortWrite`. Backend counts outside the offered range
  or zero progress on nonempty input are terminal errors. Use
  `io.ErrNoProgress` for zero progress.

Serialize calls on one encoder. The opening context applies for the lifetime
of the stream. Check it before open, between bounded batches and before
destination writes or seeks. A nil context returns `ErrNilContext`. A plain
`io.Writer` may block inside a call. The caller controls how its transport
unblocks. The encoder therefore implements the base `Sink[T]` contract.

| Operation | Result |
| --- | --- |
| `Close` on an open encoder | Check context and frame count, drain the codec, finish the container and release resources. Return any finalization and cleanup errors. |
| `Abort` on an open encoder | Release resources without draining the codec, flushing encoded data or modifying the container. Return the cleanup result. |
| `Close` after `Abort` | Return `ErrEncoderAborted`, joined with any cleanup error. |
| `Close` after completion or failure | Return the stored close or failure result. |
| `Abort` after any terminal result | Return the stored cleanup result. |
| `WriteFrames` after completion or explicit abort | Return zero and `io.ErrClosedPipe`. |

The caller owns the writer and must check `Close` before publishing the
output. Abort, a failed constructor or any terminal error can leave bytes in
the destination. File callers that need atomic publication can write to a
temporary file and rename it after both the encoder and the file close
successfully.

## Writers, options and errors

Seekable streams start at the writer's current position. Patch offsets are
relative to that position. Successful close leaves the writer immediately
after the encoded stream. A backpatching target requires a writer that can
overwrite existing bytes, so opening a file in append mode is unsuitable.
The caller handles truncation, outer buffering, file sync and file close.

Apply options in argument order. The final value wins for repeated frame
count or metadata options. A nil option, nil codec or negative count fails
before output. Each codec type documents its defaults and writer requirements.
It validates its settings and copies any configuration the stream needs
after `NewEncoder` returns.

| Error matched with `errors.Is` | Meaning |
| --- | --- |
| `ErrFormat` | PCM metadata, layout, sample values or plane shape are invalid or unsupported. |
| `ErrEncodeSeekRequired` | This configuration needs a seekable destination and the writer lacks working seeks. |
| `ErrEncodeFrameCount` | The frame count is invalid, unsupported or violates the declared length. |
| `ErrUnsupportedEncodeOption` | The encoder cannot apply a codec setting or a metadata item required by strict mode. |
| `ErrEncoderAborted` | The caller aborted the stream before attempting to close it. |

Wrap errors with the codec type and operation when that adds context. Preserve
writer, seek and cancellation errors for `errors.Is`, including when cleanup
adds a second error.

## Tags and artwork

Use `tag.NewMetadata` to build the snapshot you pass to
`audio.WithEncodeMetadata`. For new text tags, supply the canonical `Key`
and one or more `Values` in each `tag.SourceTag`. The codec maps those keys
to its own tag names. `Namespace` and `Name` can be empty for canonical
fields. For text alone, call `tag.NewMetadata(fields, nil)`.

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

Pass the result when opening a codec that supports those tags and artwork.
For example, use the proposed native FLAC encoder with signed PCM in
`Buffer[int32]`.

```go
enc, err := audio.NewEncoder[int32](ctx, dst, flac.Native{}, pcm,
    audio.WithEncodeMetadata(releaseMetadata(coverJPEG)))
```

For a JPEG on disk, the artwork opener can return `os.Open(path)`. Each
call returns a fresh reader positioned at the start. Set `Size` to the
encoded byte count, or `-1` when the size is unknown. The encoder opens,
reads and closes each selected image during `NewEncoder`. Keep the bytes or
file readable until that call returns.

Prepare the cover with image tooling before constructing `tag.Artwork` if
it needs resizing or conversion to an accepted MIME type. Pass the prepared
image's actual MIME type and encoded byte count. The encoder can inspect
the image header to validate dimensions or populate container fields. It
embeds the supplied image bytes as-is.

For a transcode, pass `audio.WithEncodeMetadata(decoder.Metadata())`. The
encoder copies the tags and artwork its output format can represent. Keep
the decoder's input open through `NewEncoder` for file-backed images.

MP3 and AAC/ADTS write ID3v2.4 before the audio frames. WAVE and AIFF embed
the same tag in a container chunk. These encoders prepare the tag and close
any artwork readers during `NewEncoder`, before writing any output. The
encoder omits an empty tag. `NewEncoder` reports preparation errors. The
call that writes the data reports destination errors.

### Unsupported metadata

Each codec documents its writable keys, artwork roles, MIME types and any
limits on image dimensions or encoded byte count.
By default, the encoder skips unsupported keys and artwork with an
unsupported role or MIME type. For example, if the codec supports
`tag.Title` and lacks a mapping for `tag.Station`, the title is written and
the station is omitted. Artwork selected for writing must fit the codec's
size limits. An oversized image, invalid image data, or a failure to open
or read a selected image fails the encode.

For canonical keys, `Metadata.Values` selects the values to write when the
same key occurs at multiple scopes. Keys with no selected values are omitted.
A native-only `tag.Unknown` field with a value requires a mapping for its
namespace and name. The default behavior skips native fields that have no
mapping.

Add `audio.WithStrictEncodeMetadata()` to require support for every nonempty
tag and artwork item. A missing mapping or unsupported artwork role or
MIME type then fails `NewEncoder` before it writes output or opens artwork.
The error matches `audio.ErrUnsupportedEncodeOption` through `errors.Is`
and names the canonical key, the native namespace and name, or the artwork
role or MIME type that the codec cannot write.

## Backend contract

```go
type EncodeConfig struct { /* private state */ }

func (c EncodeConfig) PCMFormat() Format
func (c EncodeConfig) FrameCount() (int64, bool)
func (c EncodeConfig) Metadata() tag.Metadata
func (c EncodeConfig) StrictMetadata() bool

type EncodeBackend interface {
    Finish() error
    Release() error
}
type EncodeStream[T Sample] interface {
    EncodeBackend
    WriteFrames(Buffer[T]) (int, error)
}
```

`NewEncoder` validates the generic PCM format and applies the common options
before calling the codec's `OpenEncoder` method. The method checks the PCM
format, codec settings and destination capabilities before writing headers.
It applies the metadata policy from `EncodeConfig` before opening images or
writing headers.
For a mode that needs backpatching, it checks for `io.WriteSeeker` and captures
the current position. When finalizing, the backend calculates patch offsets
from that origin and returns the writer to the end of its encoded stream.

`audio` checks context before writes and seeks and validates byte counts.
The wrapper exposes `io.Writer` and preserves `io.WriteSeeker` when
available. The caller owns the writer. If `OpenEncoder` fails, the codec
releases its own resources.

The codec returns one stream that implements `EncodeStream` for its PCM
representation. Signed and unsigned integer streams use `int32` and
`uint32`, and float streams use their configured width. `NewEncoder`
checks that type when it opens the codec. The adapter can pass planes
through when the storage type matches. It uses bounded scratch space to
adapt other supported types, including named sample types, without changing
sample codes or valid bits.

`Finish` emits any remaining bytes and completes the stream. `Release`
frees resources without writing and runs exactly once on every terminal
path after a successful open, including after a failed `Finish`. A stream
with an incompatible sample type is released before `NewEncoder` returns
the error.

## Codecs in containers

Select a container through the concrete codec implementation, for example
`opus.Ogg{}`, `opus.Matroska{}` or `opus.Matroska{WebM: true}`. Each type writes one audio track
using its container mapping. Types in the same package can share codec
options and packet encoding.

### Packet encoder and muxer

Each codec implementation composes a PCM-to-packet encoder with a writer
for that container. The existing `codec` package can own the shared muxers
and mapping code behind `EncodeBackend`. The packet encoder supplies codec
initialization data, channel mapping, the packet clock rate, initial delay
and complete access units with their decoded durations.
It reports final padding after draining. The muxer writes the format-specific
codec headers, timestamps, tags and indexes. The pair adapter converts
between time bases from cumulative integer sample positions. PCM frame
counts stay in the input sample rate. Coded packet durations include priming
and padding. The container's presented timeline covers the accepted PCM.

On `Close`, drain the packet encoder, write its final packets, record the
presentation end and finish the container. The muxer can hold the final
page, block or fragment until it knows the end trim. Packet and fragment
buffering must stay bounded. A pipe receives a continuous byte stream and
the muxer owns its page, cluster or fragment boundaries. Regular MP4 may
accumulate sample-table entries for the whole file. `Abort` drops pending
packets or container data and releases the encoder and muxer.

### Output modes by pair

| Pair | Proposed muxing behavior |
| --- | --- |
| `ogg/flac` | Write Ogg FLAC mapping headers with STREAMINFO and put the shared FLAC frames into Ogg packets. Derive granule positions from FLAC frame counts. Native `flac/flac` writes the same kind of frames with native FLAC headers. |
| `ogg/opus` | Write the Opus identification and comment headers, page granules in the 48 kHz time base and an EOS page with the exact end position. Support forward-only output. |
| `ogg/vorbis` | Write the identification, comment and setup packets before the audio. Derive page granules from packet overlap at the input sample rate and trim the EOS granule to the accepted frame count. Support forward-only output. |
| `mp4/aac`, `mp4/alac`, `mp4/opus` | Put codec-specific configuration in the sample entry. Plan regular MP4 as a seekable file mode, with sample tables and the presentation window finalized at close. Offer fragmented MP4 as an explicit mode for pairs that can write an initialization segment and bounded fragments sequentially while preserving the requested presentation. |
| Matroska audio, WebM Opus and Vorbis | The writer uses bounded clusters. Opus records `CodecDelay` and `SeekPreRoll`. Packets can carry `DiscardPadding`. Seekable output gets the final Segment size and duration. Forward-only output uses an unknown-size Segment. See [Matroska and WebM encoding](../codec/README.md#matroska-and-webm-encoding). |

The selected mode determines if the destination must support seeking. A
mode that needs the presentation length in its initial headers can require
`WithEncodeFrameCount`. If a fragmented MP4 mapping cannot signal the exact
end trim for an unknown-length stream, its opener rejects that configuration
before writing. A streaming mode writes sequentially even on a seekable
destination.
[Ogg FLAC mapping](https://www.rfc-editor.org/rfc/rfc9639.html#section-10.1),
[Ogg Opus timing](https://www.rfc-editor.org/rfc/rfc7845.html#section-4),
[Ogg Vorbis mapping](https://xiph.org/vorbis/doc/Vorbis_I_spec.html),
[ISO BMFF initialization and media segments](https://www.w3.org/TR/mse-byte-stream-format-isobmff/),
[Matroska codec mappings](https://www.matroska.org/technical/codec_specs.html),
[Matroska elements](https://www.matroska.org/technical/elements.html),
[WebM container guidelines](https://www.webmproject.org/docs/container/).

## Initial implementations

1. Use WAVE and AIFF for interleaved integer or float PCM, G.711, and ID3
   text and artwork. AIFF-C also supports IMA4. The [encoding options](#writing-wave-and-aiff)
   describe each format and how it finalizes chunk sizes and counts.
2. Implement `flac.Native`. Start with signed PCM and layouts
   whose channel order can be expressed by FLAC. Verify a forward-only
   encoder with legal STREAMINFO fields for unknown totals and MD5. The
   existing `mewkiz/flac` dependency can write frames. Its `Close` closes an
   `io.Closer` and rewrites STREAMINFO on an `io.WriteSeeker`. Use a
   writer adapter and verify short final blocks before relying on it. A
   future seekable mode can publish finalized STREAMINFO. Use FLAC for the
   first text and cover art round-trip. Map title, artist and album to Vorbis
   comments and embed the front cover as a PICTURE block.
   [RFC 9639, STREAMINFO](https://www.rfc-editor.org/rfc/rfc9639.html#section-8.2),
   [Vorbis comment](https://www.rfc-editor.org/rfc/rfc9639.html#section-8.6),
   [Picture](https://www.rfc-editor.org/rfc/rfc9639.html#section-8.8).
3. Add `ogg/flac` as the first shared encoder and muxer pairing. Verify that
   native and Ogg FLAC decode to identical PCM for the same input, including
   a partial final FLAC block. Add `ogg/opus` when a pure-Go Opus encoder is
   available. Use it to verify that codec delay and end padding stay out of
   the presented frame count. Add MP4 and Matroska/WebM pairs individually
   after checking their configuration and timing with an independent reader.

Exercise both destination modes for WAVE and AIFF and verify FLAC output
with an independent decoder. Check PCM round-trips and speaker labels. For
packetized formats, inspect container headers, packet timestamps and the
last presented frame with an independent reader. Vary PCM write sizes and use
inputs shorter than one packet or ending partway through a packet or fragment.
Include empty streams where supported, odd-byte
padding, partial final blocks, a nonzero writer origin, 24-bit input in
`int32`, named sample types, wrong planes, declared-count violations, short
and failing writes, seek errors and cancellation. Verify that repeated
`Close` or `Abort` performs no further I/O and leaves the writer open.
