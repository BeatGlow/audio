# v1 compatibility

The module path is `github.com/BeatGlow/audio`. It requires Go 1.27.3 or later.
The library and the playback backends build with `CGO_ENABLED=0`.

## Public API

Start with `codec.OpenBlocks` for encoded audio, `pcm.SourceFromDecoder` to
adapt it to planar PCM, and `audio.NewMixer` to send PCM sources to a sink.
See the [runnable example](../pcm/example_test.go) and the
[source and sink contracts](../pcm_stream.go).

- Source and sink counts are in frames. Process any frames returned with
  `io.EOF`. `PCMFormat` gives the sample rate, ordered channel layout and
  encoding. The Go sample type gives the storage representation.
- Decoder blocks borrow their channel planes until the next read, seek or
  close. A sink may read the caller's planes during the write. The caller
  owns the decoder input and the raw PCM reader or writer.
- `Mixer.Run` does not drain or close its endpoints. A source or sink can
  implement the context-aware interfaces to make pending I/O cancelable.
  With a plain endpoint, the caller must arrange to unblock its I/O.
- Check for optional seek and duration capabilities before using them. The
  [codec guide](../codec/README.md) lists seekable input requirements, decoded
  formats, and metadata and artwork behavior.

Within v1, maintain source compatibility for exported APIs in public
packages and preserve their documented behavior. Add new capabilities
without expanding interfaces that callers already implement. Use
`Deprecated:` in Go docs when a public API has a replacement. Keep
implementation and verification helpers in `internal` where possible.

## Platform support

| Target | Build check | Default playback |
| --- | --- | --- |
| Linux AMD64 and ARM64 | Both targets are built in CI. | ALSA, with `libasound.so.2` and an available device. |
| macOS AMD64 and ARM64 | Both targets are built in CI. | CoreAudio, with an available default output device. |
| Linux ARM | Built in CI. | `driver.OpenPlayback` returns `driver.ErrPlaybackUnsupported`. |

The `purego` build tag selects scalar DSP and codec kernels. A successful
cross-build verifies compilation. See the [release runbook](releasing.md#check-the-candidate)
for the separate device playback check.

## Tracker replay profiles

Read the profile for the format you are loading. The verification notes
describe the files, effects and output covered by each comparison.

| Format | Profile and verification |
| --- | --- |
| MOD | Four-channel `M.K.` ProTracker 2 playback with PAL CIA timing. See the [MOD verification](../internal/test/tracker/mod-verification/README.md). |
| XM | XM 1.04 PCM with sample keymaps and volume envelopes. See the [loader profile and effect matrix](../internal/test/tracker/module-replay/README.md#profile-limits). |
| S3M | PCM and melodic AdLib. See the [S3M verification](../internal/test/tracker/s3m-verification/README.md) for playback paths and limits. |
| STM | Mono Scream Tracker 2 replay with a selectable driver profile. See the [STM verification](../internal/test/tracker/stm-verification/README.md). |
| IT | PCM sample mode, including compressed samples. See the [loader profile and effect matrix](../internal/test/tracker/module-replay/README.md#profile-limits). |

## Upgrading from v0.1.0

For ALSA device discovery, use `Card.Devices`. Replace the old playback
flow using `Device.Open`, `Device.BufferFormat`, `Device.Write` and
`Device.Close` with `alsa.OpenPlayback[int16]` or
`alsa.OpenPlayback[float32]` on Linux. For the default device on Linux or
macOS, use the float32 `driver.OpenPlayback` API. For capture that used
`Device.Read`, supply your own PCM input to `pcm.NewRawSource`.

Read `PCMFormat()` from the opened sink and match each source to its rate,
layout and encoding before calling `audio.NewMixer`. Drain accepted PCM
when playback finishes, then close the sink. The `Device` value still
describes playback and capture endpoints for discovery.

Use `audio.Reader` and `audio.Writer` for raw PCM sample I/O. For new stream
pipelines, use `pcm.NewRawSource` and `pcm.NewRawSink` to exchange typed PCM
frames. `codec.Open` retains its synchronous `int32` callback for callers
already using it.
