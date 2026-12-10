# Extending media

This guide shows how a package outside this module adds a format to
`media`: a container, a codec, a mapping between them, or a sequencer. It
follows the contracts in [Media package design](design.md). Every snippet comes
from [`media/extend_example_test.go`](../media/extend_example_test.go), where
it compiles and runs as an Example test.

The examples build a small invented format called toy. A toy file holds one
stream of signed 8-bit PCM:

```text
"TOY1", rate (uint32), channels (uint8), frames (uint32, or all ones when
unknown), title length (uint8), title, then packets of length (uint16) and
that many bytes of interleaved samples.
```

A real format needs more care, and the built-in packages under
`media/container` and `media/codec` are the references for it. Toy only shows
where each piece goes.

## Which piece do you need

| You have | Write | Register with |
| --- | --- | --- |
| A file format that holds streams of packets | A container | `media.RegisterContainer` |
| A codec that turns packets into PCM, or PCM into packets | A codec | `media.RegisterCodec` |
| A codec that should live in a container that already exists | A mapping | `media.RegisterMapping` |
| A module format that is rendered, not decoded | A sequencer | `media.RegisterSequencer` |

A container never imports a codec package, and a codec never imports a
container package. The mapping is the only place that knows both names. A new
codec can enter Ogg, MP4 or Matroska by registering a mapping for that
container, without changing it. A new container can hold the existing codecs
the same way.

## Registration

Register in `init`, so that importing the package enables the format:

```go
func init() {
    media.RegisterContainer(toyContainer{})
    media.RegisterCodec(toyCodec{})
    media.RegisterMapping(toyMapping{})
}
```

Each registration panics on a duplicate: a container name, a codec ID, a
mapping with the same container and codec, or a sequencer name. Names are the
identity of a format, so pick ones that nothing else uses. The registry is
global. `media.Containers`, `media.Codecs`, `media.Mappings` and
`media.Sequencers` list what is registered, in registration order, and
`media.LookupCodec` finds a codec by ID. A reader takes one snapshot of the
registry per open and calls registered code outside the registry lock.

The Example tests register through a `sync.OnceFunc` instead of `init`,
because a test binary runs several examples in one process.

## A container

A container implements `media.Container` (`Name` and `Extensions`), plus
`media.DemuxContainer` to read, `media.MuxContainer` to write, or both. One
value that implements both interfaces is one container. A profile that shares
a demuxer but writes differently, as WebM does next to Matroska, is a separate
`MuxContainer` value with its own name.

```go
type toyContainer struct{}

var (
    _ media.DemuxContainer = toyContainer{}
    _ media.MuxContainer   = toyContainer{}
)

func (toyContainer) Name() string         { return toyName }
func (toyContainer) Extensions() []string { return []string{".toy"} }
```

### Probing

`media.NewReader` and `media.Probe` pick a container in this order: input
containers first (see `media.InputContainer`, for inputs such as an optical
drive that have no bytes to probe), then the `Probe` methods in registration
order, then the sequencers. The first match wins, so make `Probe` check a whole
header and not only a few magic bytes. A four-byte check can claim a file of
another format, and a legal MOD module can start with the text "MAC " with a trailing space.

`Probe` receives an `io.ReaderAt` and the size of the input. For input that
cannot seek, the reader buffers the first 64 KiB and probes that, so read no
more than 64 KiB unless your package documents why. Return `false, nil` for
another format. When the signature matches but the input ends inside it,
return `false` and an error that wraps `io.ErrUnexpectedEOF`, so that the
caller reports a truncated file and another container does not claim it.
`media.CutShort` checks that case for a short input.

```go
func (toyContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
    var head [len(toyMagic)]byte
    if n, err := r.ReadAt(head[:], 0); n < len(head) {
        if err != nil && !errors.Is(err, io.EOF) {
            return false, err
        }
        if media.CutShort(r, size, toyMagic) {
            return false, io.ErrUnexpectedEOF
        }
        return false, nil
    }
    return string(head[:]) == toyMagic, nil
}
```

### Demuxing

`NewDemuxer` receives a `media.Input` and `media.DemuxOptions`. The input
embeds an `io.Reader` that starts at the first byte of the file. `At` and
`Size` are set when the input allows random access, which `in.RandomAccess()`
reports. For forward-only input `At` is nil and `Size` is -1. A demuxer that
needs random access returns `media.ErrSeekRequired` for such input. A
container that can still describe its streams from the start of a
forward-only input also implements `media.ForwardDescriber`, which `Probe`
uses.

The options carry the choices of the caller:

- `Track` and `TrackSelected` pick a program, such as a disc track. A
  container without programs returns `media.ErrTrackSelectionUnsupported`
  when `TrackSelected` is set.
- `PacketLimit` bounds the packets read. The reader enforces it on the packets
  it takes. A demuxer that reads packets on its own, for example while it
  opens, applies it too and fails with `media.ErrPacketLimit`.
- `Metadata` is `MetadataAll`, `MetadataTextOnly` or `MetadataNone`. Skip
  artwork or tags when the mode says so.
- `Open` opens a nested input, such as the audio behind a leading tag, and
  the reader limits the depth (`media.ErrNesting`).
- `OpenFile` and `Name` reach the files next to the input, such as the image
  of a CUE sheet.

A demuxer describes its streams with `media.Stream` and yields
`media.Packet` values. Times in both are ticks of the stream's `TimeBase`,
which can be the sample rate, a container timescale, or the one-bit rate for
DSD. The reader converts ticks to output frames after the decoder is open, so
a demuxer never needs the decoder's output rate. The fields that matter:

| Field | Meaning |
| --- | --- |
| `Stream.Codec` | The codec ID, or empty when no mapping identifies the stream. |
| `Stream.NativeID` | The container's name for the codec, such as `A_OPUS` or `mp4a`. |
| `Stream.Config` | Codec setup in the codec's canonical layout. |
| `Stream.Format` | The format as far as the container knows it. The decoder's `PCMFormat` is authoritative. |
| `Stream.TimeBase` | Ticks per second. |
| `Stream.PreSkip` | Ticks to drop at the start. Presented time is `PTS - PreSkip`. |
| `Stream.Frames` | The presented length in ticks, or `media.NoTime`. The reader stops there. A stream that ends earlier fails with `io.ErrUnexpectedEOF`. |
| `Stream.Sampler` | The unity note and loops a sampled sound stores, with loops in ticks and an exclusive end, or nil. |
| `Packet.PTS`, `Packet.Duration` | Ticks, or `media.NoTime` when only decoding can tell. |
| `Packet.End` | The decoded end in ticks, such as an Ogg granule position, or `media.NoTime`. |
| `Packet.TrimStart`, `Packet.TrimEnd` | Ticks to drop from this packet's output. A trim never exceeds the packet's duration, so spread a longer trim over several packets. |
| `Packet.Sync` | Decoding can start at this packet. |
| `Packet.Offset` | The byte offset in the input, or -1. |

Toy builds its stream through the mapping, so the same naming rules apply to
every container, and fills in the length the header declares:

```go
    stream, match := media.Identify(toyName, media.NativeStream{
        ID:     toyNativeID,
        Format: audio.Format{RateHz: rate, Layout: layout, Encoding: toyEncoding},
    })
    if match != media.Matched {
        return nil, fmt.Errorf("toy: %w: no mapping for %q", media.ErrUnsupported, toyNativeID)
    }
    stream.Frames = media.NoTime
    if frames != toyUnknown {
        stream.Frames = frames
    }
```

A `Demuxer` has three methods. `Streams` is append-only and can grow during
`ReadPacket`, as a chained Ogg file starts a new link. Stream indexes are never
reused. `ReadPacket` returns `io.EOF` at the end. `Close` releases the demuxer
and leaves the input open, because the caller owns it.

```go
type toyDemuxer struct {
    streams []media.Stream
    packets []media.Packet
    next    int
    frames  int64
    meta    tag.Metadata
}

var (
    _ media.Demuxer        = (*toyDemuxer)(nil)
    _ media.PacketSeeker   = (*toyDemuxer)(nil)
    _ media.StreamLengther = (*toyDemuxer)(nil)
    _ media.MetadataSource = (*toyDemuxer)(nil)
)

func (d *toyDemuxer) Streams() []media.Stream { return d.streams }

func (d *toyDemuxer) ReadPacket() (media.Packet, error) {
    if d.next >= len(d.packets) {
        return media.Packet{}, io.EOF
    }
    d.next++
    return d.packets[d.next-1], nil
}

func (d *toyDemuxer) Close() error { return nil } // The input stays open.
```

A packet's `Data` is borrowed: it stays valid until the next `ReadPacket`,
`SeekPacket` or `Close`. A demuxer can reuse one buffer for every packet.

### Optional demuxer capabilities

The reader finds these by type assertion on the demuxer. A demuxer that wraps
another one, such as the ID3 container that skips a leading tag, forwards the
capabilities or implements `Unwrap() media.Demuxer` so the reader can reach the
inner demuxer.

| Interface | Gives the reader |
| --- | --- |
| `media.PacketSeeker` | Seeking. `SeekPacket(stream, pts)` positions the next `ReadPacket` at a `Sync` packet at or before `pts` and returns that packet's PTS. The reader then drops the output before the target. |
| `media.StreamLengther` | A length that takes work to find, in ticks, for `Stream.Frames` that is `NoTime`. |
| `media.MetadataSource` | File-level tags through `Metadata`, and in-band changes through `TakeMetadataUpdates`. |
| `media.Unwrapper` | Access to a wrapped demuxer. |

When the demuxer can seek packets and the input allows random access, the
reader also implements `audio.FrameSeeker`. A reader whose length is known
implements `audio.FrameCounter` and `audio.DurationSource`. To seek, the
reader asks the decoder for its pre-roll, calls `SeekPacket` with the target
minus the pre-roll, resets the decoder, and drops output from the landing
point up to the target. A container without an index can scan forward.

```go
// SeekPacket positions the next ReadPacket at the last sync packet at or
// before pts and returns its time.
func (d *toyDemuxer) SeekPacket(_ int, pts int64) (int64, error) {
    i := 0
    for i+1 < len(d.packets) && d.packets[i+1].PTS <= pts {
        i++
    }
    d.next = i
    if len(d.packets) == 0 {
        return 0, nil
    }
    return d.packets[i].PTS, nil
}

func (d *toyDemuxer) StreamLength(int) (int64, bool) { return d.frames, d.frames != media.NoTime }

func (d *toyDemuxer) Metadata() tag.Metadata { return d.meta }

func (d *toyDemuxer) TakeMetadataUpdates() []tag.Update { return nil }
```

### Muxing

`media.NewWriter` checks `Accepts` before it opens anything, so report exactly
the codecs the muxer can store. It then calls `NewMuxer` with a
`media.MuxOptions`: the declared frame count (`Frames`, valid when
`FramesKnown`), the metadata, and `Strict`. With `Strict` set, fail with
`media.ErrUnsupportedOption` on metadata the container cannot store. Without
it, leave unsupported fields out.

```go
func (toyContainer) NewMuxer(_ context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
    if o.Strict && len(o.Metadata.Artwork()) > 0 {
        return nil, fmt.Errorf("toy: %w: artwork", media.ErrUnsupportedOption)
    }
    return &toyMuxer{w: w, opts: o}, nil
}
```

A muxer that must patch a length it did not know at the start asserts
`io.WriteSeeker` on `w` and returns `media.ErrSeekRequired` from `NewMuxer`
when the destination cannot seek and no frame count was declared. The writer
passes your muxer a destination that keeps the capabilities of the caller's:
if the caller gave an `io.WriteSeeker`, so do you receive one.

The muxer has four methods:

- `AddStream` receives the encoder's `Stream` before the first packet and
  returns the stream index. A muxer that writes its header here has the rate
  and the layout. `media.Mapping.Describe` turns the stream into the
  container's own form.
- `WritePacket` receives each packet. It must not keep `p.Data` after it
  returns, so write the bytes or copy them.
- `Finish` receives the final `Stream` of every encoder, after the encoder has
  flushed, with totals such as a FLAC STREAMINFO or a LAME tag. It completes
  the file.
- `Abort` releases the muxer without completing the file. The writer calls it
  when the file was not finished, for example after `Writer.Abort` or a failed
  `Close`.

```go
func (m *toyMuxer) WritePacket(p media.Packet) error {
    var length [2]byte
    binary.LittleEndian.PutUint16(length[:], uint16(len(p.Data)))
    if _, err := m.w.Write(length[:]); err != nil {
        return err
    }
    _, err := m.w.Write(p.Data)
    return err
}

// Finish receives the encoder's final stream. The toy checks the length it
// declared in the header.
func (m *toyMuxer) Finish(final []media.Stream) error {
    if m.opts.FramesKnown && final[0].Frames != m.opts.Frames {
        return fmt.Errorf("toy: %w: header declares %d frames, stream has %d",
            media.ErrFrameCount, m.opts.Frames, final[0].Frames)
    }
    return nil
}

// Abort releases the muxer. The toy holds nothing.
func (m *toyMuxer) Abort() error { return nil }
```

`media.ConfigRewriter` is an optional capability of the container. A container
whose `RewritesConfig` returns true writes each stream's final `Config` back
into the file at `Finish` when the destination can seek. The writer then tells
the encoder, through `EncodeOptions.FinalConfig`, that totals which only a
rewrite stores, such as the FLAC MD5 signature, are worth computing.

```go
// ConfigRewriter: the muxer writes each stream's final Config back at Finish.
type toyRewritingContainer struct{ toyContainer }

func (toyRewritingContainer) RewritesConfig() bool { return true }

var _ media.ConfigRewriter = toyRewritingContainer{}
```

## A mapping

A mapping translates between the container's naming of a codec and a
`media.Stream`. It has a container name, a codec ID, and two methods.

`Identify` gets a `media.NativeStream`: the container's own `ID`, the `Headers`
read so far, the `Format` the container knows, and a container `Delay` in
ticks. It answers `media.Matched` with the stream, `media.NoMatch` when the
native stream is not this codec's, or `media.NeedMore` when it needs another
header packet and the container should ask again. Containers decide what they
put in a `NativeStream`. Matroska passes the track's `CodecID` as `ID` and
`CodecPrivate` as the first header, and Ogg passes the header packets it has
read. Read the container's package documentation for its form.

`Describe` goes the other way for a writer: it gives the native form of a
`Stream` and the order in which the container stores the planes, as indexes
into the stream's layout. A nil order keeps the layout order. Channel order
rules, such as the speaker mask order of WAVE, live here, in one place. The
writer reorders the planes before they reach the encoder.

```go
type toyMapping struct{}

var _ media.Mapping = toyMapping{}

func (toyMapping) Container() string    { return toyName }
func (toyMapping) Codec() media.CodecID { return toyCodecID }

// Identify recognizes the container's name for the codec.
func (toyMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
    if n.ID != toyNativeID {
        return media.Stream{}, media.NoMatch
    }
    return media.Stream{
        Codec: toyCodecID, NativeID: n.ID, Format: n.Format,
        TimeBase: n.Format.RateHz, Frames: media.NoTime,
    }, media.Matched
}
```

`media.Identify(container, native)` asks the mappings registered for a
container, in registration order. The first `Matched` wins. When none matches
but one answered `NeedMore`, it returns `NeedMore`. When none answers, it
returns a stream with only the native ID, the format and the time base, and no
codec. `media.Probe` can still list that stream, and `media.NewReader` reports
that no decoder exists for it. [`ExampleRegisterMapping`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-RegisterMapping)
calls `Identify` and `Describe`.

A mapping alone adds a codec to a container that exists. Register a mapping
for `"ogg"`, `"matroska"` or `"mp4"` with your codec ID, and the demuxer of
that container starts to use it. To write the codec there, the container must
also accept it: Matroska accepts every codec that has a mapping, while MP4
lists the codecs its muxer can write.

## A codec

A codec implements `media.Codec` (`ID`), plus `media.DecodeCodec`,
`media.EncodeCodec`, or both.

### Decoding

`NewDecoder` receives the `Stream` the container or a mapping built. It
returns a `media.PacketDecoder`. The decoder's `PCMFormat` is the
authoritative output format, and the reader uses it for the rate and the
layout.

`Decode` receives one packet and emits zero or more blocks through the
callback. Emitting nothing is normal while a decoder primes. A block is an
`audio.Buffer` with one plane per channel in layout order:

- `audio.Buffer[int32]` for signed or unsigned integer codes. The encoding in
  `PCMFormat` says which, and how many bits are valid. Integer codes are
  right-justified.
- `audio.Buffer[float32]` or `audio.Buffer[float64]` for float PCM, matching
  the width in the encoding.

The reader converts blocks to the type the caller asked for, then applies the
trims of the packet. A decoder does not trim.

```go
func (d *toyDecoder) Decode(p media.Packet, emit func(audio.Block) error) error {
    channels := len(d.out)
    if len(p.Data)%channels != 0 {
        return fmt.Errorf("toy: %w: %d bytes for %d channels", audio.ErrFormat, len(p.Data), channels)
    }
    frames := len(p.Data) / channels
    for ch := range d.out {
        d.out[ch] = slices.Grow(d.out[ch][:0], frames)[:frames]
    }
    for i, b := range p.Data {
        d.out[i%channels][i/channels] = int32(int8(b))
    }
    return emit(d.out)
}

func (d *toyDecoder) Flush(func(audio.Block) error) error { return nil } // Nothing is held back.
func (d *toyDecoder) Reset() error                        { return nil } // No state to clear after a seek.
func (d *toyDecoder) Close() error                        { return nil }
```

`Flush` emits what the decoder holds back at the end of the stream, such as the
overlap of a transform codec. `Reset` clears the state after a seek. A decoder
that emits several blocks in one call gives each its own storage, and a block
stays valid until the next `Decode`, `Flush`, `Reset` or `Close`, so a decoder
that emits one block per call can reuse its planes, as toy does.

A decoder with history needs samples from before a seek target. It implements
`media.PreRoller`, and the reader starts decoding that many ticks early and
drops the output up to the target. The decoder owns this value, not the
container, because the container's own seek pre-roll can be too short.

```go
// toyHistoryDecoder stands for a decoder with history, which needs samples
// before a seek target. It reports how many ticks to start early.
type toyHistoryDecoder struct{ toyDecoder }

func (toyHistoryDecoder) PreRoll() int64 { return 480 }

var _ media.PreRoller = toyHistoryDecoder{}
```

Two more optional capabilities exist for decoders and codecs:

- `media.RateDecoder` is for a codec that produces PCM at a chosen rate better
  than a general resampler, as DSD does by filtering straight to it. When the
  caller passes `media.WithRateHz` and the codec implements it, the reader
  opens the decoder with `NewDecoderAt` and does not resample. Return
  `audio.ErrUnsupportedSampleRate` for a rate the codec cannot reach.
- `media.DSDExpander` is for a one-bit codec whose packets are not canonical
  DSD bytes, such as DST. `media.NewDSDSource` looks up the stream's codec: the
  codec `"dsd"` is read as stored, a `DSDExpander` is expanded packet by
  packet (an empty packet stands for DSD silence), and any other codec fails
  with `media.ErrUnsupported`.

```go
// NewDecoderAt is for a codec that makes PCM at a chosen rate better than a
// general resampler. The toy only accepts its own rate.
func (c toyCodec) NewDecoderAt(ctx context.Context, s media.Stream, rateHz int) (media.PacketDecoder, error) {
    if rateHz != s.Format.RateHz {
        return nil, fmt.Errorf("toy: %w: %d Hz", audio.ErrUnsupportedSampleRate, rateHz)
    }
    return c.NewDecoder(ctx, s)
}
```

```go
// DSDExpander: turn the packets of a one-bit codec into canonical DSD bytes.
type toyOneBitCodec struct{}

func (toyOneBitCodec) ID() media.CodecID { return "toy-dsd" }

func (toyOneBitCodec) ExpandDSD(dst []byte, _ media.Stream, p media.Packet) ([]byte, error) {
    if len(p.Data) == 0 {
        return append(dst, 0x69), nil // An empty packet is DSD silence.
    }
    return append(dst, p.Data...), nil
}

var _ media.DSDExpander = toyOneBitCodec{}
```

### Encoding

`NewEncoder` receives the exact PCM format and `media.EncodeOptions`: the
declared frame count (`Frames`, valid when `FramesKnown`), the metadata, the
`Strict` flag, and `FinalConfig`. Settings that belong to the codec, such as a
bitrate, are fields of the codec value, as in `aac.Codec{BitrateKbps: 128}`. A
caller passes that value to `media.NewWriter`. Validate the format and return an
error that wraps `audio.ErrFormat` for what you cannot encode.

`Encode` receives a block and emits zero or more packets. The block type
follows the format: `audio.Buffer[int32]` for signed PCM, `audio.Buffer[uint32]`
for unsigned PCM, and `audio.Buffer[float32]` or `audio.Buffer[float64]` for
float PCM. `Flush` emits what the encoder holds back. `Stream` describes the
output, and after `Flush` it includes the final totals: the length, a FLAC
STREAMINFO, a cookie that now has its largest packet size. The muxer gets that
stream in `Finish`.

```go
// Encode receives audio.Buffer[int32] for signed PCM. The packet data is valid
// only during the emit call, so the encoder reuses its buffer.
func (e *toyEncoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
    buf, ok := pcm.(audio.Buffer[int32])
    if !ok {
        return fmt.Errorf("toy: %w: block is %T", audio.ErrFormat, pcm)
    }
    channels := len(buf)
    perPacket := 65535 / channels
    for from := 0; from < buf.Frames(); from += perPacket {
        to := min(from+perPacket, buf.Frames())
        e.data = e.data[:0]
        for i := from; i < to; i++ {
            for ch := range channels {
                e.data = append(e.data, byte(int8(buf[ch][i])))
            }
        }
        err := emit(media.Packet{
            Data: e.data, PTS: e.total, Duration: int64(to - from),
            End: media.NoTime, Sync: true, Offset: -1,
        })
        if err != nil {
            return err
        }
        e.total += int64(to - from)
    }
    return nil
}

// Flush emits what the encoder holds back. The toy holds nothing, but it
// records the final length for Stream.
func (e *toyEncoder) Flush(func(media.Packet) error) error {
    e.frames = e.total
    return nil
}
```

The packet data passed to `emit` is valid only during the call. A muxer that
buffers copies it. Give packets times in ticks of `Stream.TimeBase`, and set
`Stream.PreSkip` for encoder delay and `TrimEnd` on the last packet for padding,
so that the presented length is exactly the PCM the caller wrote.
[`ExampleRegisterCodec`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-RegisterCodec)
runs the toy encoder and decoder without a container.

## Using the pieces

[`ExampleRegisterContainer`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-RegisterContainer)
registers the toy container, codec and mapping, writes a file through
`media.NewWriter` and reads it back through `media.NewReader`, including a
seek:

```go
    pcm := audio.Format{RateHz: 8000, Layout: audio.StereoLayout, Encoding: toyEncoding}
    var file bytes.Buffer
    w, err := media.NewWriter[int32](ctx, &file, toyContainer{}, toyCodec{}, pcm,
        media.WithFrameCount(4),
        media.WithMetadata(tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Demo"}}}, nil)),
    )
```

`NewWriter` takes the container, the codec and the exact PCM format. It checks
that the container accepts the codec, opens the encoder, asks the mapping for
the plane order, opens the muxer and adds the stream. `WriteFrames` encodes and
muxes. `Close` flushes the encoder and calls `Finish` with its final stream.
`Abort` releases both without finishing the file.

## Forward-only input

A container whose demuxer needs random access can still describe its streams
from the start of a forward-only input, so `media.Probe` works on a pipe. It
implements `media.ForwardDescriber`. `Probe` calls it when `NewDemuxer` fails
with `media.ErrSeekRequired`. The demuxer it returns reports the streams, and
its `ReadPacket` fails with `media.ErrSeekRequired`.

```go
// ForwardDescriber: describe the streams from the start of a forward-only
// input, for a container whose demuxer needs random access.
type toyForwardContainer struct{ toyContainer }

func (c toyForwardContainer) DescribeForward(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
    return c.NewDemuxer(ctx, in, o)
}

var _ media.ForwardDescriber = toyForwardContainer{}
```

## A sequencer

A sequencer renders a module instead of decoding packets, so it has its own
registry and does not take part in the container and codec model. It
implements `media.Sequencer`:

- `Name` and `Extensions` identify the format.
- `Probe` validates a header, as a container's does. Sequencers probe after
  every container, because module headers are the weakest to recognize.
- `Load` reads the module from an `io.Reader`.

`Load` returns a `media.Module`. `Metadata` gives the module's tags, such as
its title. `NewSource` renders stereo signed PCM in `int32` at the given
rate, or 48 kHz when the rate is zero, at the depth its format reports. A
module that renders in floating point also implements `media.FloatModule`,
whose `NewFloatSource` the reader uses instead, so the samples are rounded once
to the depth the caller reads. It also gets the encoding of
`media.WithOutputEncoding`, or zero, so that a renderer that ends on silence
can measure it against the output's least significant bit. The source can implement
`audio.FrameSeeker` and `audio.FrameCounter`, and the reader exposes them. A
source that is also an `io.Closer` is closed with the reader. The reader
resamples only when the renderer answers at another rate than the caller asked
for, so a renderer that handles `media.WithRateHz` itself gets the best
result.

```go
type toySequencer struct{}

var _ media.Sequencer = toySequencer{}

func (toySequencer) Name() string         { return "toymod" }
func (toySequencer) Extensions() []string { return []string{".tmod"} }

func (toySequencer) Probe(_ context.Context, r io.ReaderAt, _ int64) (bool, error) {
    var head [4]byte
    if n, err := r.ReadAt(head[:], 0); n < len(head) {
        if err != nil && !errors.Is(err, io.EOF) {
            return false, err
        }
        return false, nil
    }
    return string(head[:]) == "TMOD", nil
}

func (toySequencer) Load(_ context.Context, r io.Reader) (media.Module, error) {
    data, err := io.ReadAll(r)
    if err != nil {
        return nil, err
    }
    if len(data) < 4 {
        return nil, fmt.Errorf("toymod: %w", io.ErrUnexpectedEOF)
    }
    return toyModule{title: string(data[4:])}, nil
}
```

```go
// NewSource renders stereo signed 16-bit PCM in int32. A zero rate means
// 48 kHz. The toy plays four frames and stops.
func (toyModule) NewSource(_ context.Context, rateHz int) (audio.Source[int32], error) {
    if rateHz == 0 {
        rateHz = 48000
    }
    format := audio.Format{RateHz: rateHz, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
    return &toySource{format: format, left: 4}, nil
}
```

A module can end the render when its order list loops. The built-in sequencers
under `media/sequencer` build their `media.Sequencer` with `sequencer.New`, which
provides the player, the voice model and seeking; see the package
documentation of `media/sequencer`. Each of them exports the result as
`var Sequencer media.Sequencer`. Containers are written as `<pkg>.Container{}`
values instead (#166), but `sequencer.New` builds its sequencer at run time,
so the sequencers keep an exported variable as a deliberate exception.
[`ExampleRegisterSequencer`](https://pkg.go.dev/github.com/BeatGlow/audio/media#example-RegisterSequencer)
registers the toy sequencer and plays a module through `media.NewReader`.

## Errors

Return errors that wrap these sentinels, so callers can use `errors.Is`:

| Error | Use |
| --- | --- |
| `media.ErrUnsupported` | The input is in a form the package does not handle. Wrap it for a profile, version or codec you recognize but lack. |
| `media.ErrSeekRequired` | The input or the destination must allow random access. |
| `media.ErrFrameCount` | A declared frame count is invalid or violated. |
| `media.ErrUnsupportedOption` | A writer setting, such as metadata in strict mode, cannot be applied. |
| `media.ErrTrackSelectionUnsupported` | The container has no programs to select. |
| `media.ErrPacketLimit` | The packet limit was exceeded. |
| `media.ErrNesting` | Containers nested too deeply. The reader reports it. |
| `media.ErrAborted` | The writer was aborted before it finished. The writer reports it. |
| `audio.ErrFormat` | The PCM format or a block is invalid or unsupported. |
| `audio.ErrUnsupportedSampleRate` | A rate cannot be produced. |
| `audio.ErrNilContext` | A public function got a nil context. |
| `io.ErrUnexpectedEOF` | The input ends inside a structure. |

Prefix messages with the package name, as `toy: ...`, and wrap the cause with
`%w`. Callers match with `errors.Is` and `errors.As`. The text can change.
Check the context in loops that read or write a lot. The reader already checks
it before each read and seek of the input, and the writer before each write
and seek of the destination, but a call that blocks in the transport cannot be
interrupted.

## Buffer ownership

| Value | Valid until |
| --- | --- |
| `Packet.Data` from `ReadPacket` | The next `ReadPacket`, `SeekPacket` or `Close` of the demuxer. |
| `Packet.Data` passed to `emit` by an encoder | The end of the `emit` call. |
| `Packet.Data` passed to `WritePacket` | The end of the call. The muxer copies what it keeps. |
| A block emitted by a decoder | The next `Decode`, `Flush`, `Reset` or `Close` of the decoder. |
| A block from `Reader.NextBlock` | The next read, seek or `Close` of the reader. |
| A block passed to `Encode`, and the planes given to `Writer.WriteFrames` | The end of the call. Read-only. The caller can reuse them at once. |

An encoder that keeps samples between calls, as most transform codecs do,
copies them into its own bounded buffers.

## Check your format

Round-trip through `media.NewWriter` and `media.NewReader`, and compare the PCM.
Then try the cases that format code gets wrong: a file cut inside the header and
inside a packet, a declared length that disagrees with the data, a seek to the
first frame, the last frame and one past the end, input that cannot seek, a
canceled context, and a muxer `Abort` before `Finish`. Check seeking against a
continuous decode of the same file, since a decoder with history and a wrong
`PreRoll` decodes the first packets after a seek incorrectly.
