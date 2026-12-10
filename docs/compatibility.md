# Compatibility

The module path is `github.com/BeatGlow/audio`. It requires Go 1.27.3 or later
and builds with `CGO_ENABLED=0`.

## PCM and decoding

Use `media.NewReader[T](ctx, reader, options...)` for encoded files and
tracker modules. Import the formats you need, or `media/all` for every
built-in format. The bundles `media/container/all`, `media/codec/all` and
`media/sequencer/all` register one kind each. The reader implements
`audio.Source[T]` and can feed a mixer or PCM adapter directly.
`media.NewWriter[T]` is the matching `audio.Sink[T]` for writing.

- `audio.Buffer[T]` contains one plane per channel. Source and sink counts are
  in frames. Handle any returned frames before handling the accompanying error.
  An aligned short read at the end of raw PCM returns `io.EOF`. A partial
  frame returns `io.ErrUnexpectedEOF`.
- `ReadFrames` fills caller-owned planes. `NextBlock` borrows read-only planes
  until the next read, seek or close. Both advance the same reader. The
  caller owns its input, including the backing input for lazy artwork.
- `PCMFormat()` reports the output rate, ordered layout and valid encoding.
  The Go type describes storage. For example, signed 24-bit PCM uses
  right-justified values in `int32`. For supported stream types, see
  [ValidateFormat](../format.go).
- Use `audio.FrameSeeker` when the source supports seeking. Seek positions
  use the output sample rate after resampling. Use `audio.FrameAt` and
  `audio.TimeAtFrame` at the boundary with time-based controls.
- Public operations require a non-nil context. `tag.Artwork.Open` returns
  `tag.ErrNilContext` for nil, the same value as `audio.ErrNilContext`.
  The decoding and playback APIs return `audio.ErrNilContext`. Use `context.Background()` when there is no parent context.
  Serialize calls to a reader. Use the same context for the reader,
  playback and the underlying transport if an in-flight read must stop. A
  plain blocking reader must return before the media reader can act on cancellation.
  `Mixer.Run` leaves endpoint drain and close to the caller.

## Compatibility policy

The v1 line makes no source-compatibility promise. Public APIs can change
between releases, including within v1. The project's maintainers are the only
consumer. Remove a replaced API instead of keeping a wrapper or a deprecated
alias, and describe the change in the release notes. The v1.1.0 release made
the changes listed in [Updating from earlier APIs](#updating-from-earlier-apis).

## Errors

A package prefix identifies the code reporting a failure. For example,
`audio: nil context` identifies a shared API validation error. Codec and
sequencer errors name the format when known, as in `flac: ...`, `mp4: ...` and
`sequencer: replay MOD: ...`. If a
container fails before its audio track can be identified, the error can
name the container alone. Use `errors.Is` for sentinels and `errors.As`
for typed errors. Error message text can change in v1.

The `media` package reports these shared sentinels. Wrapped format errors match
them with `errors.Is`.

| Error | Meaning |
| --- | --- |
| `media.ErrUnsupported` | No registered container, codec or sequencer handles the input, or the stream uses a feature the decoder lacks. |
| `media.ErrCorrupt` | The input is malformed or truncated in a way the format forbids. I/O errors do not match it. |
| `media.ErrSeekRequired` | The format needs a seekable input or destination. |
| `media.ErrTrackSelectionUnsupported` | `media.WithTrack` on a container that has no programs. |
| `media.ErrPacketLimit` | A read would pass the limit set by `media.WithPacketLimit`. |
| `media.ErrFrameCount` | The frames written differ from the count declared with `media.WithFrameCount`. |
| `media.ErrUnsupportedOption` | The container or codec cannot apply a writer option or strict metadata item. |
| `media.ErrAborted` | The writer was aborted. |
| `media.ErrNesting` | Nested containers go deeper than the limit. |

`audio` keeps `audio.ErrNilContext`, `audio.ErrFormat`, `audio.ErrInvalidTrack`
and `audio.ErrUnsupportedSampleRate`. `driver.ErrUnsupported` reports a host
with no playback backend. `sid.ErrNoROMs` reports an RSID tune without the
C64 ROMs, which the module does not ship. Pass them with `sid.WithROMs`, or
name their directory in `BEATGLOW_SID_ROMS`.

## Player adoption

Player can adopt file waveforms, the now-playing codec and rate probe, and
shared DSP while its existing playback remains on MPD. The runnable
[Player waveform example](../waveform/example_test.go) imports
`media/container/all` and `media/codec/all`, passes its `io.ReaderAt` and file
size to `waveform.File`, and reads the encoded format with `media.Probe`.
Probing needs the container and codec packages the input uses. On seekable
inputs it leaves the cursor where it found it.

With zero options, `File` reads at the native rate and returns 2,048
chronological left/right peak pairs in `[0, 1]`. It leaves the file open and
its cursor unchanged. Use `errors.Is(err, waveform.ErrFormat)` to
recognize an unsupported format. Keep bandwidth shaping in the caller's
`io.ReaderAt` for remote files, and use transport cancellation to unblock
remote reads.

Set [Options.PacketLimit](../waveform/options.go) to bound the number of
packets a waveform job can read. The limit includes packets read during
track selection. For Matroska and WebM, each frame in a lace counts and other
tracks do not. An exact fit succeeds. If another selected packet exceeds the
budget, the call returns `media.ErrPacketLimit` and no peaks.
Continue to cancel the transport if a remote read blocks.

For MP4, the demuxer applies its sample-count limit to both the selected
track's initialization table and its fragment samples.

Player owns its post-EQ ALSA capture PCM named `tap` at 48 kHz stereo
S32_LE, along with route selection, session demand, and subscriber
fan-out. The capture remains in Player. Feed the same normalized left and
right PCM planes into history and `waveform.StreamBatch`. Keep frame offsets
across dropped samples and increase the batch epoch on capture restart.
The [live waveform example](../waveform/stream_example_test.go) shows both cases.

## Platforms

| Target | Build check | Default playback |
| --- | --- | --- |
| Linux AMD64 and ARM64 | Cross-built in Forgejo. | ALSA with `libasound.so.2` and an available output. |
| macOS AMD64 and ARM64 | Cross-built in Forgejo. | CoreAudio with a default output device. |
| Linux ARM | Cross-built in Forgejo. | `driver.OpenPlayback` returns `driver.ErrUnsupported`. |

The `purego` tag selects scalar DSP and codec kernels. The
[format tables](../README.md#format-support) list the supported formats, and the
[format notes](../media/README.md) cover bitstreams, tracker replay profiles and
seek requirements.

## Updating from earlier APIs

### From v1.0.2 to v1.1.0

v1.1.0 replaces the decoder registry with the `media` package, and moves the
format packages under `media`. v1.0.2 callers need these changes. v1.0.2 had no
encoder, so `media.NewWriter` and the container and codec values it takes are
new.

| v1.0.2 | v1.1.0 |
| --- | --- |
| `audio.NewDecoder[T]` and `audio.Decoder[T]` | `media.NewReader[T]` and `media.Reader[T]` |
| `audio.RegisterFormat`, `audio.RegisterFormatProbe`, `audio.OpenDecoderFunc`, `audio.DecodeBackend`, `audio.DecodeConfig`, `audio.DecodeOption` and `tracker.RegisterFormat` | `media.RegisterContainer`, `media.RegisterCodec`, `media.RegisterMapping` and `media.RegisterSequencer`, as in [Extending media](extending.md). `sequencer.New` builds a sequencer value |
| `codec.ReadSourceFormat` and `codec.ReadMetadata` | `media.Probe`, which returns the container, the streams and the file tags |
| `codec.SourceFormat`, `codec.CodecFLAC` and `codec.RegisterBuiltinFormat` | Removed. `media.Probe` reports codecs through `media.Info` |
| `audio.WithSampleRate` | `media.WithRateHz` |
| `audio.WithICY` | `media.WithICY` |
| `audio.WithMatroskaPacketLimit` | `media.WithPacketLimit` |
| `audio.NewReader`, `audio.NewWriter`, `audio.Reader` and `audio.Writer` | `audio.NewRawSource` and `audio.NewRawSink`. Seek capability comes from the underlying input. For sample words without a channel layout, call `Samples.DecodeFrom` and `Samples.EncodeTo` |
| `codec/<name>` and `codec/all` | `media/container/<name>`, `media/codec/<name>`, `media/container/all` and `media/codec/all` |
| `tracker/<name>` and `tracker/all` | `media/sequencer/<name>` and `media/sequencer/all` |
| `tracker.Player`, `tracker.Song`, `tracker.Replay`, `tracker.Cell` and the other `tracker` types | The same names in `media/sequencer` |
| `filter.LowPass` and `filter.HighPass` | `dsp/filter.LowPass` and `dsp/filter.HighPass`, with the same signatures and results |
| `filter.NewDelay(reader, channels, rate, delay)` | `filter.Delay(source, duration)` from `dsp/filter`. It takes an `audio.Source`, reads the channel count and sample rate from its format, and emits the whole source after the leading silence. `filter.ErrChannels` and `filter.ErrDelayNegative` are gone |
| `driver.OpenPlayback(ctx, rateHz, channels)` | `driver.OpenPlayback(ctx, id)`, then `driver.Connect(device, source)` for the source and sink. `Playback.SetMixing` selects who mixes |
| `driver.ErrPlaybackUnsupported` and `alsa.ErrPlaybackUnsupported` | `driver.ErrUnsupported` |
| `coreaudio.OpenPlayback(ctx, format, options)` returning `*Playback` | `coreaudio.OpenPlayback[T]` and `coreaudio.OpenPlaybackDevice[T]` returning `*Playback[T]` |
| `tag.Metadata.TrackNumber` and `DiscNumber` returning a string | `int` results, 0 when unknown |
| `tag.ErrNilContext` as its own error | The same value as `audio.ErrNilContext` |
| No public float-to-PCM rounding | `audio.RoundPCM(value, encoding)` maps a normalized sample to its integer PCM code. `audio.NewPCMRounder(encoding)` returns an `audio.PCMRounder` whose `Round` method does the same for sample loops |
| A NaN sample in the integer output of a `synth.PCMInstrument` voice converted to an implementation-dependent integer code | The PCM voice maps it to silence: 0 for signed PCM, the midpoint for unsigned PCM. `synth.Tone`, the sine, FM and OPL voices and `synth.Renderer` convert it as before |

The error sentinels moved and some were renamed.

| v1.0.2 | v1.1.0 |
| --- | --- |
| `audio.ErrUnsupportedFormat` | `media.ErrUnsupported` |
| `audio.ErrSeekRequired` | `media.ErrSeekRequired` |
| `audio.ErrMatroskaPacketLimit` | `media.ErrPacketLimit` |

The `waveform` package renamed its entry points, and split live options from
file options.

| v1.0.2 | v1.1.0 |
| --- | --- |
| `waveform.WaveForm` | `waveform.File` |
| `waveform.WaveFormCUE` and `waveform.WaveFormsCUE` | `waveform.CUETrack` and `waveform.CUETracks` |
| `waveform.WaveFormWithMatroskaPacketLimit` | `waveform.File` with `Options.PacketLimit` |
| `waveform.StreamWaveForm` and `waveform.NewStreamWaveForm(Options)` | `waveform.Stream` and `waveform.NewStream(StreamOptions)` |
| `waveform.ErrWaveformFormat` | `waveform.ErrFormat` |
| `Options.SampleRate` | `Options.RateHz` for files and CUE tracks, `StreamOptions.RateHz` for live PCM |
| `Options.LivePointsPerSecond` and `Options.LiveWindowPoints` | `StreamOptions.PointsPerSecond` and `StreamOptions.WindowPoints` |
| `waveform.DefaultFileSampleRate` and `waveform.DefaultLiveSampleRate` | `waveform.DefaultFileRateHz` and `waveform.DefaultLiveRateHz` |

The `dsp` package moved its spectrum and window code.

| v1.0.2 | v1.1.0 |
| --- | --- |
| `dsp.FFT`, `dsp.NewFFT` and `dsp.NewZeroPaddedFFT` | `dsp.SpectrumAnalyzer`, `dsp.NewSpectrumAnalyzer` and `dsp.NewZeroPaddedSpectrumAnalyzer`. The `FFT` and `IFFT` functions stay in `dsp/fourier` |
| `dsp.Window`, `dsp.Hann`, `dsp.Rectangular` and `dsp.Hamming` | A `window.GeneratorFunc` argument: `window.PeriodicHann`, `window.Rectangular` and `window.PeriodicHamming`. A nil function means uniform weighting |
| `window.Hann8` to `window.Hann8192`, `window.Hamming8` to `window.Hamming8192` and `window.Blackman8` to `window.Blackman8192` | Removed. Call `window.Hann`, `window.Hamming` or `window.Blackman` with the size |
| `synth.Sequencer` and `synth.NewSequencer` | `synth.Score` and `synth.NewScore` |
| `synth.OPL2[T]` | `synth.OPL[T]{Variant: opl.YM3812}`. The chips are emulated in the new `synth/opl` package |
| `dsp.TrackerClickDecay` | `synth.TrackerClickDecay`, typed `float64` |
| `dsp.FrequencyPowerCalculator.SampleRate` and `filter.Sinc.SampleRate` | `RateHz` |

The tracker replays take options instead of extra constructors.

| v1.0.2 | v1.1.0 |
| --- | --- |
| `mod.NewReplay(m)` | `mod.NewReplay[T](m, opts ...Option)`, with `mod.WithDialect`, `mod.WithPaula`, `mod.WithSoftware` and `mod.WithTiming` |
| `mtm.NewReplay(m, profile)` | `mtm.NewReplay[T](m, mtm.WithProfile(profile))` |
| `s3m.NewReplayWithClock(m, clock)` | `s3m.NewReplay[T](m, s3m.WithClock(clock))` |
| `stm.NewReplayWithDriver(m, driver)` | `stm.NewReplay[T](m, stm.WithDriver(driver))` |
| `xm.NewReplayWithOptions(m, xm.ReplayOptions{...})` | `xm.NewReplay[T](m, opts ...Option)`, with `xm.WithFastTrackerWAV` and `xm.WithAdditionalPlays` |
| `it.NewReplayWithOptions(m, it.ReplayOptions{...})` | `it.NewReplay[T](m, opts ...Option)`, with `it.WithImpulseTrackerWAV` and `it.WithStopAfterLoop` |
| The string constants `mod.Profile`, `s3m.Profile`, `stm.Profile`, `xm.Profile` and `it.Profile` | `ProfileName` in each package, whose text can differ |

Other changes are mechanical:

- Import the container and codec packages a format needs, or the bundles. A
  leading ID3v2 tag works when the `media/container/id3` package is imported,
  which `media/container/all` does. See the
  [format notes](../media/README.md#reading-format-and-metadata) for the
  containers that import it themselves.
- The v1.0.2 `codec/<name>` packages exported nothing and registered on import.
  The new codec packages export values that implement `media.DecodeCodec` and
  `media.EncodeCodec`. Look one up with `media.LookupCodec`, or use the
  exported value such as `aac.Codec`, `alac.Codec`, `dsd.Codec`, `flac.Codec`,
  `ima4.Codec`, `mp3.Codec`, `vorbis.Codec` and `wave.Container`.
- A reader's `Metadata()` and `TakeMetadataUpdates()` work as before, and
  `media.WithMetadata(reader.Metadata())` carries tags and artwork to a writer.
- `ReadFrames`, `NextBlock`, `PCMFormat` and the seek and count interfaces
  keep their meaning on the reader.

### From earlier releases

- Use `alsa.Card.Devices` to discover PCM endpoints. For ALSA output, replace
  the v0.1.0 `Device.Open`, `Device.BufferFormat`, `Device.Write` and
  `Device.Close` sequence with `alsa.OpenPlayback`.
  Read `PCMFormat()` from the opened sink. For portable default playback
  use `driver.OpenPlayback`. Applications that used `Device.Read` can
  provide their own capture stream through `audio.NewRawSource`.
- Use `media.NewReader[T](ctx, input)` in place of draft decoder openers
  and block-conversion options. Pass the reader directly to the mixer.
  Use `audio.Buffer[T]` for both read methods; the lifetime rules differ
  between caller-owned reads and borrowed blocks.
- Import `github.com/BeatGlow/audio/tag` for metadata snapshots, updates,
  original fields, and artwork. Read file tags with `media.Probe`
  or use `Metadata()` on an open reader.
