# Audio encoder API proposal

Put encoding in `audio` alongside `NewDecoder` and `NewRawSink`. An encoder
accepts typed, planar PCM through `audio.Sink[T]` and writes one complete
audio stream to an `io.Writer`. The caller passes a codec value that specifies
the container and codec. Start with RIFF/WAVE PCM and use native FLAC as the
second backend to exercise block buffering and finalization.

## Public API

```go
type EncoderFormat struct {
    Container string
    Codec     string
}

type EncoderSpec interface {
    EncoderFormat() EncoderFormat
    PlanEncoder(EncodeConfig) (EncodePlan, error)
}

type Encoder[T Sample] struct { /* private state */ }

func NewEncoder[T Sample](ctx context.Context, w io.Writer, target EncoderSpec,
    pcm Format, options ...EncodeOption) (*Encoder[T], error)
func (e *Encoder[T]) PCMFormat() Format
func (e *Encoder[T]) WriteFrames(src Buffer[T]) (int, error)
func (e *Encoder[T]) Close() error
func (e *Encoder[T]) Abort() error

func EncoderFormats() []EncoderFormat
func LookupEncoder(target EncoderFormat) (EncoderSpec, bool)
func CheckEncoder[T Sample](target EncoderSpec, pcm Format,
    options ...EncodeOption) (EncoderRequirements, error)

type EncoderRequirements struct {
    SeekRequired bool
}

type EncodeOption func(*EncodeConfig) error

func WithEncodeFrameCount(frames int64) EncodeOption
func WithEncodeMetadata(metadata tag.Metadata) EncodeOption
```

Codec packages implement `audio.EncoderSpec` using types such as `wave.PCM`
and `opus.Ogg`. `audio.NewEncoder` accepts those values directly. Each spec
can carry typed output settings. The interface and the types in its method
signatures live in `audio`, so codec packages can depend on `audio` to
implement it.

The key is an exact pair of lowercase ASCII identifiers. Examples include
`{Container: "wave", Codec: "pcm"}`, `{Container: "flac", Codec: "flac"}`
and `{Container: "ogg", Codec: "opus"}`. The registry uses the pair as a
map key, independent of file names, MIME types and the names reported by
decoder probes. Each component starts with a letter and can contain lower-case
letters, digits and hyphens. A container can publish several codec pairs.

`EncoderFormats` returns a fresh snapshot sorted by container and then codec.
`LookupEncoder` gets the registered default spec for an exact pair. A caller
that already has a spec can use it directly. `CheckEncoder` validates the
spec, PCM and options using the same planner as `NewEncoder`. It reports the
writer requirements without opening the stream or reading artwork.

## PCM buffers

`Encoder[T]` satisfies `Sink[T]` and `io.Closer`. `T` selects the PCM storage
type on both sides of a decoder-to-encoder pipeline. A `Decoder[T]` fills
`Buffer[T]` through `ReadFrames` or lends one through `NextBlock`. An
`Encoder[T]` reads the same `Buffer[T]` through `WriteFrames`. Use one plane
per channel in `PCMFormat().Layout` order. Counts are frames per channel.

`pcm` declares the exact input format, including valid bits. The encoder's
`PCMFormat()` returns a copy. Use the source format when the spec accepts it.
`audio.Encoding` describes the PCM representation within that format.
Signed 24-bit PCM can pass in `Buffer[int32]` with its 24 valid bits
preserved. Apply `ConvertSource`,
`ResampleSource` or `MapChannels` upstream when the source needs adaptation.
A backend may reorder channels for its container and must preserve their
meaning. The backend owns container-specific sample packing.

This example passes borrowed decoder blocks directly to WAVE. It works with
a WAVE-compatible `Decoder[int16]`. Supply the exact frame count as an option
for a pipe or another forward-only destination.

```go
func writeWAVE(ctx context.Context, w io.Writer, decoder audio.Decoder[int16],
    options ...audio.EncodeOption) error {
    pcm := decoder.PCMFormat()
    enc, err := audio.NewEncoder[int16](ctx, w, wave.PCM{}, pcm, options...)
    if err != nil {
        return err
    }

    suffix := make(audio.Buffer[int16], len(pcm.Layout))
    for {
        block, err := decoder.NextBlock()
        if errors.Is(err, io.EOF) {
            return enc.Close()
        }
        if err != nil {
            return errors.Join(err, enc.Abort())
        }
        for written, frames := 0, block.Frames(); written < frames; {
            for ch := range block {
                suffix[ch] = block[ch][written:]
            }
            n, err := enc.WriteFrames(suffix)
            if err != nil {
                return errors.Join(err, enc.Abort())
            }
            written += n
        }
    }
}
```

Consume the entire borrowed block before the next decoder read, seek or
close. When using `ReadFrames` with a reusable buffer, write only the prefix
returned in each plane. A read can return valid frames with `io.EOF`. Write
that prefix before closing. Abort after a non-EOF source error.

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
count or metadata options. A nil option, nil spec or negative count fails
before output. Each spec documents its defaults and rejects settings it
cannot apply. Keep the spec and its settings stable during `CheckEncoder`
or `NewEncoder`. The planner copies any settings the opener or encoder needs
later.

`WithEncodeMetadata` supplies static `tag.Metadata` as a request to write
tags. Each pair documents what fields and artwork it can represent. Reject
unsupported requested fields with `ErrUnsupportedEncodeOption`. An empty
snapshot has no effect. Backends consume supported artwork during open, with
documented size limits. Callers keep file-backed artwork readable until that
call returns. Add text metadata with the first backend that can test its tag
mapping in both directions.

| Error matched with `errors.Is` | Meaning |
| --- | --- |
| `ErrUnsupportedEncodeFormat` | The supplied spec reports an invalid container and codec pair. |
| `ErrFormat` | PCM metadata, layout, sample values or plane shape are invalid or unsupported. |
| `ErrEncodeSeekRequired` | This configuration needs a seekable destination and the writer lacks working seeks. |
| `ErrEncodeFrameCount` | The frame count is invalid, unsupported or violates the declared length. |
| `ErrUnsupportedEncodeOption` | The selected encoder cannot apply the requested metadata or settings. |
| `ErrEncoderAborted` | The caller aborted the stream before attempting to close it. |

Wrap errors with the target and operation when that adds context. Preserve
writer, seek and cancellation errors for `errors.Is`, including when cleanup
adds a second error.

## Registry and backend contract

Keep the encoder registry in `audio`. Leaf packages already register
decoders through `init`. The package for an encoded codec registers the
default specs it can produce. For example, `codec/flac` would register a
default spec for `flac/flac` and one for `ogg/flac` once both are ready.
`codec/all` enables discovery through its existing imports. The decoder
registry continues to select by input probes. The encoder registry has one
immutable default per pair. Duplicate registrations, invalid keys and nil
specs panic. Registry reads and registrations are safe across goroutines.
Call spec methods outside the registry lock.

```go
func RegisterEncoder(spec EncoderSpec)

type EncodeConfig struct { /* private state */ }

func (c EncodeConfig) PCMFormat() Format
func (c EncodeConfig) FrameCount() (int64, bool)
func (c EncodeConfig) Metadata() tag.Metadata

type EncodePlan struct {
    Requirements EncoderRequirements
    Open         OpenEncoderFunc
}

type OpenEncoderFunc func(context.Context, io.Writer) (EncodeBackend, error)

type EncodeBackend struct {
    WriteInt32   func(Buffer[int32]) (int, error)
    WriteUint32  func(Buffer[uint32]) (int, error)
    WriteFloat32 func(Buffer[float32]) (int, error)
    WriteFloat64 func(Buffer[float64]) (int, error)
    Finish       func() error
    Release      func() error
}
```

`PlanEncoder` validates the format-specific configuration and returns an
opener for those settings. Registered specs support concurrent planning and
leave stream resource allocation to the opener. `NewEncoder` runs the same
validation as `CheckEncoder`. It checks for an `io.WriteSeeker` and captures
the current position when required, then invokes the opener. The writer
passed to the opener exposes `io.Writer` and, for a seek-required plan,
`io.WriteSeeker`.
The adapter checks context and byte counts on writes, maps seek offsets to
the stream origin and restores the end position after successful
finalization. The end is the furthest byte the encoder has written. The
backend restricts patch writes to bytes it has already emitted. On an opener
error, the opener releases its resources.

Only the callback matching the configured PCM representation is required.
Signed and unsigned integer storage widens to `int32` and `uint32` without
changing sample codes. Floats keep their width. The adapter can pass planes
through when the storage type already matches. It uses bounded scratch
space for other supported types, including named sample types.

`Finish` emits any remaining bytes and completes the stream. `Release`
frees resources without writing and runs exactly once on every terminal
path after a successful open, including after a failed `Finish`. Both
callbacks are required, even if a backend uses a no-op release. A backend
that provides a release callback but fails validation is released at open.

## Codecs in containers

The same `NewEncoder[T]` call writes one audio track in Ogg, MP4, Matroska or
WebM. Register `ogg/opus`, `mp4/opus` and `webm/opus` independently as their
container mappings become available. `EncoderFormats` lists the available
combinations. `CheckEncoder` validates the spec's settings and PCM format
before writing any bytes. Specs for different pairs can reuse the same codec
options.

### Packet encoder and muxer

Each spec's opener composes a PCM-to-packet encoder with a writer for that
container. The existing `codec` package can own the shared muxers and mapping
code behind `EncodeBackend`. The packet encoder supplies codec initialization
data, channel mapping, the packet clock rate, initial delay and complete
access units with their decoded durations.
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
| `mp4/aac`, `mp4/alac`, `mp4/opus` | Put codec-specific configuration in the sample entry. Plan regular MP4 as a seekable file mode, with sample tables and the presentation window finalized at close. Offer fragmented MP4 as an explicit mode for pairs that can write an initialization segment and bounded fragments sequentially while preserving the requested presentation. |
| `matroska/flac`, `matroska/opus`, `webm/opus`, `webm/vorbis` | Use the applicable Matroska or WebM profile, cluster timestamps and format-specific trimming. An Opus mapping uses `CodecDelay` and `SeekPreRoll` and marks end trim with `DiscardPadding` when needed. A forward-only mode can use an unknown-size Segment. Indexed file output can have separate seek requirements. |

The selected mode determines `EncoderRequirements.SeekRequired`. A mode
that needs the presentation length in its initial headers can require
`WithEncodeFrameCount`. If a fragmented MP4 mapping cannot signal the exact
end trim for an unknown-length stream, its planner rejects that configuration
before writing. A seekable writer passed to a streaming mode still gets that
mode. Picking an MP4 or Matroska output mode never changes the registry key.
[Ogg FLAC mapping](https://www.rfc-editor.org/rfc/rfc9639.html#section-10.1),
[Ogg Opus timing](https://www.rfc-editor.org/rfc/rfc7845.html#section-4),
[ISO BMFF initialization and media segments](https://www.w3.org/TR/mse-byte-stream-format-isobmff/),
[Matroska codec mappings](https://www.matroska.org/technical/codec_specs.html),
[Matroska elements](https://www.matroska.org/technical/elements.html),
[WebM container guidelines](https://www.webmproject.org/docs/container/).

## Initial implementations

1. Register `wave/pcm` for integer mono and stereo PCM. Start with unsigned
   8-bit and signed 16-, 24- and 32-bit input. With a declared frame count,
   compute the RIFF sizes before writing the header and use a forward-only
   writer. For unknown length, require seeking and patch the sizes at close.
   Account for RIFF padding and reject 32-bit size overflow before emitting
   the affected data. Add wider layouts and float WAVE after covering channel
   masks, valid bits and the float header variants. [RIFF chunk layout](https://learn.microsoft.com/en-us/windows/win32/xaudio2/resource-interchange-file-format--riff),
   [WAVE extensible format](https://learn.microsoft.com/en-us/windows-hardware/drivers/audio/extensible-wave-format-descriptors).
2. Register `flac/flac` for native FLAC. Start with signed PCM and layouts
   whose channel order can be expressed by FLAC. Verify a forward-only
   encoder with legal STREAMINFO fields for unknown totals and MD5. The
   existing `mewkiz/flac` dependency can write frames. Its `Close` closes an
   `io.Closer` and rewrites STREAMINFO on an `io.WriteSeeker`. Use a
   writer adapter and verify short final blocks before relying on it. A
   future seekable mode can publish finalized STREAMINFO. [RFC 9639, section 8.2](https://www.rfc-editor.org/rfc/rfc9639.html#section-8.2).
3. Add `ogg/flac` as the first shared encoder and muxer pairing. Verify that
   native and Ogg FLAC decode to identical PCM for the same input, including
   a partial final FLAC block. Add `ogg/opus` when a pure-Go Opus encoder is
   available. Use it to verify that codec delay and end padding stay out of
   the presented frame count. Add MP4 and Matroska/WebM pairs individually
   after checking their configuration and timing with an independent reader.

Exercise both destination modes for WAVE and verify FLAC output with an
independent decoder. Check PCM round-trips and speaker labels. For packetized
formats, also inspect container headers, packet timestamps and the last
presented frame with an independent reader. Vary PCM write sizes and use
inputs shorter than one packet or ending partway through a packet or fragment.
Include empty streams where supported, odd-byte
padding, partial final blocks, a nonzero writer origin, 24-bit input in
`int32`, named sample types, wrong planes, declared-count violations, short
and failing writes, seek errors and cancellation. Verify that repeated
`Close` or `Abort` performs no further I/O and leaves the writer open.
