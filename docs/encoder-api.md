# Audio encoder API proposal

Put encoding in `audio` alongside `NewDecoder` and `NewRawSink`. An encoder
accepts typed, planar PCM through `audio.Sink[T]` and writes one complete
audio stream to an `io.Writer`. The caller selects the container and codec
explicitly. Start with RIFF/WAVE PCM and use native FLAC as the second backend
to exercise block buffering and finalization.

## Public API

```go
type EncoderFormat struct {
    Container string
    Codec     string
}

type Encoder[T Sample] struct { /* private state */ }

func NewEncoder[T Sample](ctx context.Context, w io.Writer, target EncoderFormat,
    pcm Format, options ...EncodeOption) (*Encoder[T], error)
func (e *Encoder[T]) PCMFormat() Format
func (e *Encoder[T]) WriteFrames(src Buffer[T]) (int, error)
func (e *Encoder[T]) Close() error
func (e *Encoder[T]) Abort() error

func EncoderFormats() []EncoderFormat
func CheckEncoder[T Sample](target EncoderFormat, pcm Format,
    options ...EncodeOption) (EncoderRequirements, error)

type EncoderRequirements struct {
    SeekRequired bool
}

type EncodeOption func(*EncodeConfig) error

func WithEncodeFrameCount(frames int64) EncodeOption
func WithEncodeMetadata(metadata tag.Metadata) EncodeOption
func WithEncoderSettings(settings EncoderSettings) EncodeOption

type EncoderSettings interface {
    EncoderFormat() EncoderFormat
}
```

`Encoder[T]` satisfies `Sink[T]` and `io.Closer`. `pcm` is the exact input
format, including the plane order and valid sample bits. `PCMFormat` returns
a copy. Apply `ConvertSource`, `ResampleSource` or `MapChannels` upstream
when the source needs adaptation. A backend may reorder channel labels to
match its container and must preserve their meaning. Container-specific
packing, such as left-aligning valid WAVE bits in a storage word, belongs to
that backend.

The key is an exact pair of lowercase ASCII identifiers. Examples include
`{Container: "wave", Codec: "pcm"}`, `{Container: "flac", Codec: "flac"}`
and `{Container: "ogg", Codec: "opus"}`. The registry uses the pair as a
map key, independent of file names, MIME types and the names reported by
decoder probes. Each component starts with a letter and can contain lower-case
letters, digits and hyphens. A container can publish several codec pairs.

`EncoderFormats` returns a fresh snapshot sorted by container and then codec.
`CheckEncoder` validates the same PCM and options as `NewEncoder` and reports
the writer requirements for that configuration. It opens no stream and does
no I/O against a destination or artwork. It cannot check the writer's actual
seek behavior or predict errors from future PCM and writes.

For example, after importing `github.com/BeatGlow/audio/codec/wave`, a caller
with a complete buffer can write a WAVE stream to a pipe or file.

```go
func writeWAVE(ctx context.Context, w io.Writer, pcm audio.Format,
    src audio.Buffer[int16]) error {
    frames := src.Frames()
    enc, err := audio.NewEncoder[int16](ctx, w, audio.EncoderFormat{
        Container: "wave", Codec: "pcm",
    }, pcm, audio.WithEncodeFrameCount(int64(frames)))
    if err != nil {
        return err
    }

    n, err := enc.WriteFrames(src)
    suffix := make(audio.Buffer[int16], len(src))
    for written := n; err == nil && written < frames; written += n {
        for ch := range src {
            suffix[ch] = src[ch][written:]
        }
        n, err = enc.WriteFrames(suffix)
    }
    if err != nil {
        return errors.Join(err, enc.Abort())
    }
    return enc.Close()
}
```

When copying a `Source[T]`, write the valid prefix returned by `ReadFrames`
before handling its error, including a read that returns frames with
`io.EOF`. Close after EOF and abort after a non-EOF source error. Omit the
frame-count option when the source length is unknown.

## PCM writes and the stream lifecycle

- `WriteFrames` requires exactly the configured number of planes, all the
  same length. Validate the shape and frame-count limit before accepting any
  PCM from the call. A correctly shaped zero-frame write returns `(0, nil)`
  while the encoder is open and its context is active.
- The return count measures the prefix accepted per channel, including any
  frames copied into codec buffers. A positive count with a nil error permits
  retrying the unwritten suffix. An encoder may return a positive count with
  an error. Storage remains caller-owned and can be reused immediately after
  the call. Backends that retain samples copy them into bounded buffers.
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
count, metadata or settings options. A nil option, negative count, nil
settings value or settings for another pair fails before output. Each backend
accepts the typed settings value defined for its pair and documents defaults.
A backend rejects settings it cannot apply. A format package can build its
own `EncodeOption` with `WithEncoderSettings`. Settings must remain stable
during `CheckEncoder` or `NewEncoder`. An encoder keeps its own copy of any
configuration it needs later.

`WithEncodeMetadata` supplies static `tag.Metadata` as a request to write
tags. Each pair documents what fields and artwork it can represent. Reject
unsupported requested fields with `ErrUnsupportedEncodeOption`. An empty
snapshot has no effect. Backends consume supported artwork during open, with
documented size limits. Callers keep file-backed artwork readable until that
call returns. Add text metadata with the first backend that can test its tag
mapping in both directions.

| Error matched with `errors.Is` | Meaning |
| --- | --- |
| `ErrUnsupportedEncodeFormat` | The target pair has no registered encoder. |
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
decoders through `init`. They can register their encoder pairs there too,
and `codec/all` enables those pairs through its existing imports. The
decoder registry continues to select by input probes. An encoder pair has
one factory, so duplicate registrations panic instead of depending on
import order. Invalid keys and nil planners also panic. Registry reads and
registrations are safe across goroutines. Release the registry lock before
calling a planner or factory.

```go
func RegisterEncoder(target EncoderFormat, plan PlanEncoderFunc)

type EncodeConfig struct { /* private state */ }

func (c EncodeConfig) PCMFormat() Format
func (c EncodeConfig) FrameCount() (int64, bool)
func (c EncodeConfig) Metadata() tag.Metadata
func (c EncodeConfig) Settings() EncoderSettings

type PlanEncoderFunc func(EncodeConfig) (EncodePlan, error)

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

The planner validates the format-specific configuration and returns an opener
for those settings. Planners can run concurrently and leave stream resource
allocation to the opener. `NewEncoder` runs the same validation as
`CheckEncoder`. It checks for an `io.WriteSeeker` and captures the current
position when required, then invokes the opener. The writer passed to the
opener exposes `io.Writer` and, for a seek-required plan, `io.WriteSeeker`.
The adapter checks context and
byte counts on writes, maps seek offsets to the stream origin and restores the
end position after successful finalization. For the adapter, the end is the
furthest byte the encoder has written. The backend restricts patch writes to
bytes it has already emitted. On an opener error, the opener releases its
resources.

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
3. Add a packetized target when a pure-Go encoder is ready. For Ogg Opus the
   backend owns pre-skip, the final granule position and end trimming so
   decoded presentation length matches the input duration. Keep codec packets
   and the muxer boundary private until a caller needs packet-level access.
   [RFC 7845, sections 4.2 through 4.5](https://www.rfc-editor.org/rfc/rfc7845.html#section-4.2).

Exercise both destination modes for WAVE and verify FLAC output with an
independent decoder. Check PCM round-trips and speaker labels. For packetized
formats, compare presented frame counts at the decode rate after delay and
padding are removed. Include empty streams where supported, odd-byte
padding, partial final blocks, a nonzero writer origin, 24-bit input in
`int32`, named sample types, wrong planes, declared-count violations, short
and failing writes, seek errors and cancellation. Verify that repeated
`Close` or `Abort` performs no further I/O and leaves the writer open.
