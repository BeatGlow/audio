# v1 compatibility

The module path is `github.com/BeatGlow/audio`. It requires Go 1.27.3 or later
and builds with `CGO_ENABLED=0`.

## PCM and decoding

Use `audio.NewDecoder[T](ctx, reader, options...)` for encoded files and
tracker modules. Import the supported formats, or use the registration
bundles `codec/all` and `tracker/all`. The decoder implements `audio.Source[T]`
and can feed a mixer or PCM adapter directly.

- `audio.Buffer[T]` contains one plane per channel. Source and sink counts are
  in frames. Handle any returned frames before handling the accompanying error.
  An aligned short read at the end of raw PCM returns `io.EOF`. A partial
  frame returns `io.ErrUnexpectedEOF`.
- `ReadFrames` fills caller-owned planes. `NextBlock` borrows read-only planes
  until the next read, seek or close. Both advance the same decoder. The
  caller owns its input, including the backing input for lazy artwork.
- `PCMFormat()` reports the output rate, ordered layout and valid encoding.
  The Go type describes storage. For example, signed 24-bit PCM uses
  right-justified values in `int32`. For supported stream types, see
  [ValidateFormat](../format.go).
- Use `audio.FrameSeeker` when the source supports seeking. Seek positions
  use the output sample rate after resampling. Use `audio.FrameAt` and
  `audio.TimeAtFrame` at the boundary with time-based controls.
- Public operations require a non-nil context. `tag.Artwork.Open` returns
  `tag.ErrNilContext` for nil. The decoding and playback APIs return
  `audio.ErrNilContext`. Use `context.Background()` when there is no parent context.
  Serialize calls to a decoder. Use the same context for the decoder,
  playback and the underlying transport if an in-flight read must stop. A
  plain blocking reader must return before the decoder can act on cancellation.
  `Mixer.Run` leaves endpoint drain and close to the caller.

Maintain source compatibility for public APIs within v1 and preserve their
documented behavior. Add optional capabilities without expanding interfaces
that callers already implement. Mark an API with `Deprecated:` when it has
a replacement.

## Errors

A package prefix identifies the code reporting a failure. For example,
`audio: nil context` identifies a shared API validation error. Codec and
tracker errors name the format when known, as in `codec: open FLAC: ...`,
`codec: decode Matroska/DTS: ...` and `tracker: replay MOD: ...`. If a
container fails before its audio track can be identified, the error can
name the container alone. Use `errors.Is` for sentinels and `errors.As`
for typed errors. Error message text can change in v1.

## Player adoption

Player can adopt file waveforms, the now-playing codec and rate probe, and
shared DSP while its existing playback remains on MPD. The runnable
[Player waveform example](../waveform/example_test.go) imports `codec/all`,
passes its `io.ReaderAt` and file size to `waveform.WaveForm`, and reads the
encoded format with `audio.ReadSourceFormat`. The header probe also works
without format registration. On seekable inputs it inspects from the
current position and restores the original cursor.

With zero options, `WaveForm` reads at the native rate and returns 2,048
chronological left/right peak pairs in `[0, 1]`. It leaves the file open and
its cursor unchanged. Use `errors.Is(err, waveform.ErrWaveformFormat)` to
recognize an unsupported format. Keep bandwidth shaping in the caller's
`io.ReaderAt` for remote files, and use transport cancellation to unblock
remote reads.

Use [WaveFormWithMatroskaPacketLimit](../waveform/file.go) to bound the number of
Matroska or WebM audio packets a waveform job can read. The limit includes
packets read during track selection and each frame in a lace. Other tracks
do not count. An exact fit succeeds. If another selected packet exceeds
the budget, the call returns `audio.ErrMatroskaPacketLimit` and no peaks.
Continue to cancel the transport if a remote read blocks.

For AAC in fragmented MP4, the decoder applies its sample-count limit to
both the selected track's initialization table and its fragment samples.

Player owns its post-EQ ALSA capture PCM named `tap` at 48 kHz stereo
S32_LE, along with route selection, session demand, and subscriber
fan-out. The capture remains in Player. Feed the same normalized left and
right PCM planes into history and `waveform.StreamBatch`. Keep frame offsets
across dropped samples and increase the batch epoch on capture restart.
The [live waveform example](../waveform/stream_example_test.go) shows both cases.

## Platforms and formats

| Target | Build check | Default playback |
| --- | --- | --- |
| Linux AMD64 and ARM64 | Cross-built in Forgejo. | ALSA with `libasound.so.2` and an available output. |
| macOS AMD64 and ARM64 | Cross-built in Forgejo. | CoreAudio with a default output device. |
| Linux ARM | Cross-built in Forgejo. | `driver.OpenPlayback` returns `driver.ErrPlaybackUnsupported`. |

The `purego` tag selects scalar DSP and codec kernels. See the
[codec and tracker profiles](../codec/README.md) for supported bitstreams,
replay profiles and seek requirements.

## Tracker replay profiles

The verification guides describe the reference settings, fixtures and
limits of each comparison.

| Format | Profile and verification |
| --- | --- |
| MOD | Four-channel ProTracker 2 `M.K.` and `M!K!`, and NoiseTracker 2 `N.T.`, with a Paula mixer. [MOD verification](../internal/test/tracker/mod-verification/README.md) |
| XM | FastTracker 2 XM 1.04 PCM with keymaps, native effects and envelopes. [XM verification](../internal/test/tracker/xm-verification/README.md) |
| S3M | PCM and melodic AdLib. [S3M verification](../internal/test/tracker/s3m-verification/README.md) |
| STM | Mono Scream Tracker 2 replay with selectable 2.2, 2.24 and 2.3 driver behavior. [STM verification](../internal/test/tracker/stm-verification/README.md) |
| IT | PCM sample and instrument modes, including compressed samples. [IT verification](../internal/test/tracker/it-verification/README.md) |
| MTM | Renaissance Gravis UltraSound and OpenMPT software mixing profiles. Use OpenMPT for patterns with fewer than 64 rows. [MTM verification](../internal/test/tracker/mtm-verification/README.md) |

The registered MOD decoder uses PAL CIA for `M.K.` and `M!K!` and PAL VBlank
for `N.T.`. Use `mod.NewPaulaReplayWithOptions` with `mod.NoiseTracker` for
an older NoiseTracker song carrying `M.K.`, or select `mod.PALVBlank` or
`mod.NTSCVBlank` explicitly. NTSC uses a nominal 60 Hz display interrupt.

## Updating from earlier APIs

- Use `alsa.Card.Devices` to discover PCM endpoints. For ALSA output, replace
  the v0.1.0 `Device.Open`, `Device.BufferFormat`, `Device.Write` and
  `Device.Close` sequence with `alsa.OpenPlayback`.
  Read `PCMFormat()` from the opened sink. For portable default playback
  use `driver.OpenPlayback`. Applications that used `Device.Read` can
  provide their own capture stream through `audio.NewRawSource`.
- Use `audio.NewDecoder[T](ctx, input)` in place of draft decoder openers
  and block-conversion options. Pass the decoder directly to the mixer.
  Use `audio.Buffer[T]` for both read methods; the lifetime rules differ
  between caller-owned reads and borrowed blocks.
- Import `github.com/BeatGlow/audio/tag` for metadata snapshots, updates,
  original fields, and artwork. Read file tags with `audio.ReadMetadata`
  or use `Metadata()` on an open decoder.
- Use `audio.Register` to install a decoder, an encoder, or both. A decoder
  registration supplies a cancellable `audio.DecoderProbe` and an
  `audio.OpenDecoderFunc`. Probes read from the input's starting position
  through `io.ReaderAt`. An encoder registration supplies an
  `audio.OpenEncoderFunc` and can list output extensions. Pass the opener
  from `audio.RegisteredEncoders()` to `audio.NewEncoder`.
- Use only `audio.Register` and `audio.RegisterInputFormat` to publish
  codecs and trackers. The latter is for routes that need the original
  input handle, such as optical discs. For tracker modules, pass the
  result of `tracker.DecoderRegistration` to `audio.Register`.
- Leading ID3v2 tags are registered by `tag/id3`. The ID3 opener uses
  `audio.OpenDecoder` to select the payload decoder with the same registry
  snapshot. Payload metadata takes precedence at the same scope, and the
  original tags and artwork from both sources remain available.
- Use `audio.NewRawSource` for raw frame pipelines. Seek capability comes
  from the underlying input. The sample-word `audio.Reader` and
  `audio.Writer` remain available for existing code such as `filter.Delay`.

### Migrating decoder registration

Publish codecs and trackers through `audio.Register`. Use
`audio.RegisterInputFormat` when recognition requires access to the source
itself, as with an optical device. Tracker helpers build a registration for
the caller to pass to `audio.Register`.

The old registration functions and their private compatibility helpers
have been removed. This is a source compatibility break for callers of
those functions.

Replace `audio.RegisterFormat` with `audio.Register` and an explicit probe.
For example, the following matcher preserves the four wildcard bytes in
`FORM????DEMO`. Supply your format's `openDecoder` callback.

```go
audio.Register(audio.Registration{
    Name: "Demo",
    Probe: audio.PrefixProbe(12, func(p []byte) bool {
        return len(p) == 12 && string(p[:4]) == "FORM" && string(p[8:]) == "DEMO"
    }),
    OpenDecoder: openDecoder,
})
```

For `audio.RegisterFormatProbe`, pass the existing prefix length and matcher
to `audio.PrefixProbe(size, match)` in the same registration.

Replace `codec.RegisterBuiltinFormat` with a side-effect import of the
package for the format you need. For example, importing
`github.com/BeatGlow/audio/codec/wave` with the blank identifier enables WAVE.
Use `codec/all` to enable all built-in codecs.

Replace `tracker.RegisterFormat` with `audio.Register` around the existing
loader, player configuration, and metadata callbacks.

```go
audio.Register(tracker.DecoderRegistration(
    "Demo module", headerSize, match, loadModule, newReplay, readMetadata,
))
```

### Migrating encoded format and metadata inspection

Call `audio.ReadSourceFormat(r)` and assign the codec name and sample rate
as separate return values. For decoded PCM geometry, use the decoder's
`PCMFormat()`. Call `audio.ReadMetadata(ctx, source, size)` to read file tags
and lazy artwork. Both inspection functions work without decoder imports.
