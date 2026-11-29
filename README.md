# BeatGlow Audio

BeatGlow Audio is a Go library for decoding and playing audio files and tracker
modules, mixing planar PCM, and generating waveforms. It requires Go 1.27.3 or
later and builds with `CGO_ENABLED=0`.

```sh
go get github.com/BeatGlow/audio
```

| To do this | Start here |
| --- | --- |
| Decode PCM | [`audio.NewDecoder[T]`](example_test.go). Import the formats you need, or use the registration bundles `codec/all` and `tracker/all`. |
| Read tags or probe the encoded format | [`codec.ReadMetadata` and `codec.ReadSourceFormat`](codec/README.md#encoded-format-and-metadata). |
| Generate a file waveform | [`waveform.WaveForm`](waveform/example_test.go). Zero options return 2,048 stereo peak pairs at the native rate. |
| Bound Matroska or WebM waveform work | [`waveform.WaveFormWithMatroskaPacketLimit`](waveform/example_test.go). Exhaustion returns `audio.ErrMatroskaPacketLimit` with no partial peaks. |
| Generate a live waveform | [`waveform.StreamWaveForm`](waveform/stream_example_test.go). Feed it normalized stereo PCM batches. |
| Mix and play PCM | [`audio.NewMixer`](example_test.go) and [`driver.OpenPlayback`](driver/example_test.go). Default playback uses CoreAudio on macOS and ALSA on Linux AMD64 and ARM64. |

See the [compatibility guide](docs/compatibility.md) for PCM formats, buffer
ownership, cancellation, and migration from v0.1.0. The
[codec and tracker guide](codec/README.md) lists supported formats and replay
profiles.

## Development

Run `CGO_ENABLED=0 go test ./...` and `pre-commit run --all-files` from the
checkout. See the [release runbook](docs/releasing.md) for release checks.
