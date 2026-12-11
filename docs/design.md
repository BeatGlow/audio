# Media package design

This document defines the contracts of the `media` package for v1.1.0. It
replaces the draft in the approved plan with the version three prototypes
showed to work. The maintainer approved its decisions on 2026-12-01.

`audio` keeps PCM types and processing. `media` holds the contracts and
registries for containers, codecs, mappings and sequencers, and opens and
writes files. Implementations live in `media/container/*`, `media/codec/*`
and `media/sequencer/*`.

## What the prototypes showed

Each prototype wrapped the existing codecs in the draft contracts and compared
the result with the current API on the same files.

| Prototype | Branch | Cases | Result |
| --- | --- | --- | --- |
| A | `refactor/media-p2-proto-a` (`9529320`) | WAVE read and write, MP3 with stacked ID3 and gapless trim, native FLAC | All match. WAVE output is byte-identical to the current encoder. FLAC gains exact seeking. |
| B | `refactor/media-p2-proto-b` (`47e0ada`) | Ogg Opus read, write and seek, chained Ogg, two-track Matroska, MP4 with edit lists | All match. A third-party codec works in Ogg and Matroska demuxing. |
| C | `refactor/media-p2-proto-c` (`4b4a879`) | APE (40 fixtures), ASF/WMA, DSF read and write with native DSD, MOD | All match. DSF output is byte-identical to the current encoder. |

The draft held up in shape: containers, codecs, mappings and sequencers stay
separate, and every format fit without a special path. Timing, seeking,
inputs, the registry protocol and writing needed changes, which the contracts
below include.

Speed, from one benchmark run per case on an Apple M2:

| Case | Current | Prototype | Cause of the difference |
| --- | --- | --- | --- |
| Ogg Opus | 1.22 ms | 1.12 ms | |
| WebM Opus 5.1 | 2.61 ms | 2.97 ms | Prototype scans clusters twice |
| AAC in MP4 | 0.39 ms | 0.32 ms | |
| FLAC | 8.18 ms | 8.57 ms | Same decoder |
| WAVE | 0.97 ms | 2.76 ms | Prototype lacks the stereo fast path |
| APE | 1.05 ms | 1.17 ms | Prototype parses the header twice |
| WMA | 3.48 ms | 3.49 ms | |
| DSF to PCM | 6.26 ms | 8.50 ms | Adapter reshapes blocks for the old filter |

Every slower case comes from adapter shortcuts, not the contract. The final
implementations must match the current numbers, measured per format as each
one migrates.

## Units and timing

All times in `Stream` and `Packet` are ticks of `Stream.TimeBase`. The reader
converts ticks to output frames at the decoder's rate, after the decoder is
open. This one rule covers every case the prototypes met:

- Opus and Vorbis use the sample rate as TimeBase.
- MP4 uses the track timescale, including HE-AAC, whose output rate differs
  from the core rate and is known only after decoding.
- DSD uses the one-bit sample rate.

`NoTime` (`math.MinInt64`) marks a value the container cannot know without
decoding, such as an ASF send time or a Vorbis packet's length.

```go
const NoTime int64 = math.MinInt64

type Packet struct {
    Stream             int
    Data               []byte // Borrowed until the next ReadPacket, SeekPacket or Close.
    PTS, Duration      int64  // Ticks, or NoTime.
    End                int64  // Decoded end in ticks, such as an Ogg granule; NoTime if absent.
    TrimStart, TrimEnd int64  // Ticks to drop from this packet's output.
    Sync               bool   // Decoding can start here.
    Offset             int64  // Byte offset of the packet in the input, or -1.
}
```

Trims follow these rules, which prototype A tested:

- `Stream.PreSkip` is the stream-wide start offset. Presented time is
  `PTS - PreSkip`.
- `TrimEnd` trims the end. `TrimStart` is for edits in the middle of a
  stream, such as MP4 edit lists.
- A trim never exceeds its packet's duration. A demuxer spreads a longer
  trim, such as an MP3 delay of up to 4095 samples, over several packets.
- `Stream.Frames` is the authoritative presented length in ticks. The reader
  stops there, because an edit list can cut more than one packet.
- A stream that ends before `Frames` returns `io.ErrUnexpectedEOF`.

The reader converts each block to the requested sample type, then trims it.
`audio.Block` therefore needs no slicing method.

## Unknown values

The API marks an unknown value in four ways. Each fits a different type.

|Form|Where|Meaning|
|---|---|---|
|`media.NoTime`|`Stream.Frames`, `Packet.PTS`, `Packet.Duration`, `Packet.End`|A tick value the container cannot know without decoding.|
|`-1`|`Input.Size`, `Packet.Offset`, `tag.Artwork.Size`|A byte size or position that is not known, such as the size of forward-only input.|
|`(value, bool)`|`audio.FrameCounter.FrameCount`, `audio.DurationSource.Duration`, `media.StreamLengther.StreamLength`|`false` means the length is not known.|
|`(value, bool)`|`audio.FrameAt`, `audio.TimeAtFrame`|`false` means the conversion has no valid result: a negative value, a rate of zero or less, or an overflow.|
|Flag pair|`EncodeOptions.Frames` with `FramesKnown`, `MuxOptions.Frames` with `FramesKnown`, `DemuxOptions.Track` with `TrackSelected`|Zero is a valid value, so a flag says whether the value was set.|

## Contracts

```go
package media

type CodecID string // "pcm-s16le", "flac", "opus", "aac", "dsd"

type Stream struct {
    Codec    CodecID // Empty when no mapping identifies the stream.
    NativeID string  // The container's codec name, such as A_OPUS or mp4a.
    Config   []byte  // Codec setup in the codec's canonical layout.
    Format   audio.Format     // Provisional; the decoder's PCMFormat is authoritative.
    DSD      *media.DSDFormat // Set for one-bit streams.
    TimeBase int
    PreSkip  int64
    Frames   int64 // Ticks, or NoTime.
    Metadata tag.Metadata
    Sampler  *media.SamplerInfo // Unity note and loops in ticks, or nil.
}

// Input is what the reader passes to a demuxer. At and Size are set for
// random-access input, so demuxers need not assert interfaces.
type Input struct {
    io.Reader
    At   io.ReaderAt // Nil for forward-only input.
    Size int64       // -1 for forward-only input.
}
```

### Containers

```go
type Container interface {
    Name() string
    Extensions() []string
}

type DemuxContainer interface {
    Container
    // Probe validates a header. It returns false, not an error, when the
    // input is not this format. It reads at most 64 KiB unless the
    // container documents more, such as SACD at sector 510.
    Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error)
    NewDemuxer(ctx context.Context, in Input, o DemuxOptions) (Demuxer, error)
}

type MuxContainer interface {
    Container
    // Accepts reports whether the container can hold the codec, so callers
    // can check before building a pipeline.
    Accepts(CodecID) bool
    NewMuxer(ctx context.Context, w io.Writer, o MuxOptions) (Muxer, error)
}

// InputContainer recognizes an input by its handle, such as a CD device or a
// .cue file. These run before any Probe.
type InputContainer interface {
    DemuxContainer
    MatchInput(r io.Reader) bool
}

type Demuxer interface {
    // Streams is append-only and can grow during ReadPacket, as a chained
    // Ogg file starts a new link. Stream indexes are never reused.
    Streams() []Stream
    ReadPacket() (Packet, error) // io.EOF at the end.
    Close() error                 // Leaves the input open.
}
```

Optional demuxer capabilities, which wrappers such as ID3 must forward (or
expose through `Unwrap() Demuxer`):

```go
// SeekPacket positions the next ReadPacket at a Sync packet at or before
// pts, and returns that packet's PTS.
type PacketSeeker interface {
    SeekPacket(stream int, pts int64) (landed int64, err error)
}
type StreamLengther interface { StreamLength(stream int) (int64, bool) } // Lazy exact length.
type MetadataSource interface {
    Metadata() tag.Metadata          // File-level tags.
    TakeMetadataUpdates() []tag.Update // In-band changes.
}
```

```go
type DemuxOptions struct {
    Track         int  // CD and SACD programs. Ignored unless TrackSelected.
    TrackSelected bool // Without track support, NewDemuxer returns ErrTrackSelectionUnsupported.
    PacketLimit   int  // Bound on packets read, for any container.
    Metadata      MetadataMode // All, TextOnly or None.
    // Open opens a nested input, such as the audio after an ID3 tag. The
    // reader binds it and counts depth.
    Open func(ctx context.Context, in Input) (Demuxer, error)
    // OpenFile opens a file named by the input, such as a .cue file's .bin.
    OpenFile func(name string) (io.ReadSeeker, error)
    // Name is the base name of the input's file, for a container that looks
    // for sibling files with OpenFile.
    Name string
}

type Muxer interface {
    AddStream(Stream) (int, error)
    WritePacket(Packet) error // Copies the data before returning.
    // Finish receives each encoder's final Stream after Flush, for totals
    // such as FLAC STREAMINFO or a LAME tag, and completes the file.
    Finish(final []Stream) error
    Abort() error
}

type MuxOptions struct {
    Frames      int64
    FramesKnown bool
    Metadata    tag.Metadata
    Strict      bool
}
```

A muxer that needs an unknown length patched later asserts
`io.WriteSeeker` and returns `ErrSeekRequired` from `NewMuxer` when it is
missing. The writer keeps the destination's capabilities when it adds context
checks.

### Codecs

```go
type Codec interface { ID() CodecID }

type DecodeCodec interface {
    Codec
    NewDecoder(ctx context.Context, s Stream) (PacketDecoder, error)
}

type PacketDecoder interface {
    PCMFormat() audio.Format
    // Decode emits zero or more blocks. A block is borrowed until the next
    // call. Emitting nothing is normal while a decoder primes.
    Decode(p Packet, emit func(audio.Block) error) error
    Flush(emit func(audio.Block) error) error // Drains overlap at the end.
    Reset() error                             // After a seek.
    Close() error
}

// PreRoller tells the reader how far before a seek target to start
// decoding, in ticks. The decoder owns this, because the container's value
// can be too short: Opus needs 7680 frames and HE-AAC 8192 core ticks here.
type PreRoller interface { PreRoll() int64 }

// RateDecoder is for a codec that makes PCM at a chosen rate better than a
// general resampler, as DSD does by filtering straight to it. When the
// reader has WithRateHz and the codec implements it, the reader opens
// the decoder with NewDecoderAt and does not resample.
type RateDecoder interface {
    DecodeCodec
    NewDecoderAt(ctx context.Context, s Stream, rateHz int) (PacketDecoder, error)
}

// DSDExpander is for a one-bit codec whose packets are not canonical DSD
// bytes, such as DST. NewDSDSource looks up the stream's registered codec:
// "dsd" is read as stored, a DSDExpander is expanded packet by packet (an
// empty packet is DSD silence), and any other codec fails with ErrUnsupported.
type DSDExpander interface {
    Codec
    ExpandDSD(dst []byte, s Stream, p Packet) ([]byte, error)
}

type EncodeCodec interface {
    Codec
    NewEncoder(ctx context.Context, pcm audio.Format, o EncodeOptions) (PacketEncoder, error)
}

type EncodeOptions struct {
    Frames      int64 // DSD needs the count before its first byte.
    FramesKnown bool
    Metadata    tag.Metadata
    Strict      bool // Fail with ErrUnsupportedOption on a tag the codec cannot store.
    // FinalConfig reports that the muxer writes the final Config back at Finish.
    FinalConfig bool
}

type PacketEncoder interface {
    Stream() Stream // Valid again after Flush, with final totals.
    Encode(pcm audio.Block, emit func(Packet) error) error
    Flush(emit func(Packet) error) error
    Close() error
}
```

`Packet.Data` passed to `emit` is valid only during the call. A muxer that
buffers copies it.

### Mappings

A mapping translates between a container's naming and a `Stream`. A codec can
enter an existing container through a mapping alone. Prototype B proved this
for Ogg and for Matroska demuxing.

```go
type NativeStream struct {
    ID      string
    Headers [][]byte // Header packets read so far.
    Format  audio.Format
    Delay   int64 // Container timing, such as Matroska CodecDelay, in ticks.
}

type Match int

const (
    NoMatch  Match = iota
    NeedMore       // Read another header packet and ask again.
    Matched
)

type Mapping interface {
    Container() string
    Codec() CodecID
    Identify(NativeStream) (Stream, Match)
    // Describe gives the native form and the stored plane order, so channel
    // order rules such as WAVE's speaker mask live in one place.
    Describe(Stream) (native NativeStream, planes []int, err error)
}
```

### Sequencers

```go
type Sequencer interface {
    Name() string
    Extensions() []string
    Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error)
    Load(ctx context.Context, r io.Reader) (Module, error)
}

type Module interface {
    Metadata() tag.Metadata
    // NewSource renders stereo signed PCM in int32 at rateHz, or 48 kHz
    // when zero, at the depth its PCMFormat reports. It may implement
    // audio.FrameSeeker.
    NewSource(ctx context.Context, rateHz int) (audio.Source[int32], error)
}

// FloatModule is a Module that renders in floating point; the reader uses
// its float source.
type FloatModule interface {
    Module
    // output is the encoding the caller stores, or zero when unknown.
    NewFloatSource(ctx context.Context, rateHz int, output audio.Encoding) (audio.Source[float32], error)
}
```

### Registry

```go
func RegisterContainer(Container)
func RegisterCodec(Codec)
func RegisterMapping(Mapping)
func RegisterSequencer(Sequencer)
func Containers() []Container
func Codecs() []Codec
func Mappings(container string) []Mapping
func Sequencers() []Sequencer
```

- Each registration panics on a duplicate: a container name, a codec ID, or a
  mapping's container and codec pair.
- The reader takes one snapshot per open and calls registered code outside
  the registry lock. The draft held the lock while calling mappings, which
  can deadlock.
- A demux container and a mux container with the same name are one value
  implementing both interfaces. A profile such as WebM is a separate
  `MuxContainer` value. On the read side, WebM files open through Matroska.

### Opening and writing

```go
func Probe(ctx context.Context, r io.Reader, o ...ReaderOption) (Info, error)
func ProbeReader(ctx context.Context, r io.Reader,
    o ...ReaderOption) (Info, io.Reader, error) // Replays forward-only input.
type Info struct { Container string; Streams []Stream; Metadata tag.Metadata }

func NewReader[T audio.Sample](ctx context.Context, r io.Reader,
    o ...ReaderOption) (Reader[T], error)
func NewWriter[T audio.Sample](ctx context.Context, w io.Writer,
    c MuxContainer, codec EncodeCodec, pcm audio.Format,
    o ...WriterOption) (*Writer[T], error)
func NewDSDSource(d Demuxer, stream int) (media.DSDSource, error)

func WithRateHz(rateHz int) ReaderOption
func WithTrack(number int) ReaderOption
func WithStream(index int) ReaderOption // Choose among Streams(); default is the first decodable.
func WithICY(interval int, station string) ReaderOption
func WithPacketLimit(n int) ReaderOption
func WithReadLimit(n int64) ReaderOption
func WithMetadataMode(mode MetadataMode) ReaderOption
func WithoutFullScan() ReaderOption // No whole-file scans for lengths or seeks.
func WithFrameCount(n int64) WriterOption
func WithMetadata(m tag.Metadata) WriterOption
func WithStrictMetadata() WriterOption
```

`Reader[T]` and `Writer[T]` keep the interfaces from the plan. `audio` gains
`Block` and `ConvertBlock`. Native DSD stays outside the PCM path: DSD packets
carry channel-interleaved bytes, most significant bit first, which is the
`media.DSDSource` layout, and `NewDSDSource` feeds DoP and ALSA DSD playback.

## Behavior

**Probing order.** Input containers match the handle first. Then container
probes run in registration order, then sequencer probes. Every probe validates a
header rather than matching a few magic bytes. Prototype C built a legal MOD
titled `MAC attack` that a four-byte APE check claims, while a header check
rejects it. MOD's own probe is the weakest, so sequencers run last.

**Seeking.** The reader asks the decoder for its pre-roll, calls `SeekPacket`
with the target minus the pre-roll, resets the decoder, then discards from
`landed` up to the target. Containers without an index scan forward. ASF
keeps checkpoints for WMA 1 and 2 without noise substitution, and the other
variants restart at the first packet.

**Cancellation and ownership.** A nil context returns `audio.ErrNilContext`
from `Probe`, `NewReader` and `NewWriter`. The reader wraps the input so
every read and seek checks the context, keeping `io.Seeker` and
`io.ReaderAt`. A read blocked in the transport still cannot be interrupted,
as today. Packet data, decoded blocks and reader blocks are each borrowed
until the next call on their owner.

**ICY.** ICY stays a transport layer below the demuxer, enabled by
`WithICY`. The reader matches each title to the first packet whose `Offset`
lies past it, and queues a `tag.Update` at that packet's presented frame.
In-band updates from a container use `MetadataSource` and merge in the same
queue.

**Errors.** `media` defines `ErrUnsupported`, `ErrCorrupt`, `ErrSeekRequired`,
`ErrFrameCount`, `ErrUnsupportedOption`, `ErrAborted`, `ErrNesting`,
`ErrTrackSelectionUnsupported` and `ErrPacketLimit`. Containers wrap their own errors with the container name.

## Decisions

Approved on 2026-12-01.

1. Ticks of `Stream.TimeBase` everywhere, converted by the reader. The
   alternative, output frames, fails for HE-AAC and DSD.
2. `Decode` emits blocks through a callback, as the encoder already does,
   rather than returning one block.
3. Pre-roll belongs to the decoder, not the container.
4. `Input` replaces bare `io.Reader` for demuxers, so random access is
   explicit.
5. `Muxer.Finish` replaces `Close`, and channel order lives in
   `Mapping.Describe`.
6. Sequencers keep their own registry and take a rate.
