# Shared audio test fixtures

Fixtures here are regular Git files. Put a fixture over 1 MB under
`testdata/heavy/`, as described in [AGENTS.md](../AGENTS.md#test-fixtures).

The decoder and waveform suites share these fixtures generated from synthetic
samples:

- `aac-48000.adts` contains the audio packets from the existing fragmented
  mono AAC fixture, with ADTS headers.
- `alac-left-44100.m4a` contains 4,096 stereo frames with a constant signal
  on the left. `alac-multi-packet.m4a` has 8,203 stereo frames spanning
  three verbatim packets.
- `matroska-pcm-back-right.mka` has 240 frames of 5.1 PCM with a constant
  signal in the back-right channel.
- `mono-levels-16000.flac` has four 4,096-frame mono blocks. The first two
  have sample value 8,192 and the last two have sample value -24,576.
- `wave-float64-stereo.wav` contains one extensible WAVE frame with
  samples 1.0000000000000002 and -2.

See the fixture-specific notes in this directory for the other media.
