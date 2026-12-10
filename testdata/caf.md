# CAF fixtures

The `caf-*.caf` files are Core Audio Format files from two reference
writers: ffmpeg 9.0.2 (`ffmpeg ... -f caf`) and Apple's `afconvert` from
macOS. Each is under 200 KB. They are regular Git files.

## Source signal

Every file holds the same synthetic signal, so lossless files must decode to
the same PCM as the uncompressed ones. A script writes interleaved signed
32-bit little-endian samples: per channel, a sine of `220 + 110 * channel` Hz
at amplitude 0.5, plus noise from `random.Random(channels * 1000 + rate)`
scaled by `0.1 * (1 + sin(n / 700))`, all at 0.9 of full scale.

- mono: 11,025 frames at 44,100 Hz (`mono.s32`)
- stereo: 13,230 frames at 44,100 Hz (`stereo.s32`)
- 5.1: 9,600 frames at 48,000 Hz (`s51.s32`)

The `afconvert` ALAC files end in a packet shorter than 4,096 frames, and
their packet table also counts the missing frames as remainder. They test
the short last packet.

## Generation

With `F=/opt/homebrew/bin/ffmpeg` and the inputs above as `-f s32le -ar RATE
-ac N` (plus `-channel_layout 5.1` for six channels):

```text
caf-alac16-mono-ffmpeg.caf      -c:a alac -sample_fmt s16p                          (mono)
caf-alac16-stereo-ffmpeg.caf    -c:a alac -sample_fmt s16p                          (stereo)
caf-alac24-stereo-ffmpeg.caf    -c:a alac -sample_fmt s32p -bits_per_raw_sample 24  (stereo)
caf-alac24-51-ffmpeg.caf        -c:a alac -sample_fmt s32p -bits_per_raw_sample 24  (5.1)
caf-s16le-stereo.caf            -c:a pcm_s16le   (stereo)
caf-s16be-mono.caf              -c:a pcm_s16be   (mono)
caf-s24be-51.caf                -c:a pcm_s24be   (5.1)
caf-s32le-stereo.caf            -c:a pcm_s32le   (stereo)
caf-f32le-stereo.caf            -c:a pcm_f32le   (stereo)
caf-f64be-mono.caf              -c:a pcm_f64be   (mono)
caf-s8-mono.caf                 -c:a pcm_s8      (mono)
caf-alaw-mono.caf               -c:a pcm_alaw    (mono)
caf-mulaw-stereo.caf            -c:a pcm_mulaw   (stereo)
```

Each ffmpeg file is `$F -v error -y <input flags> -i X.s32 <codec flags> -f
caf out.caf`.

The `afconvert` files come from 24-bit (stereo and 5.1) or 16-bit (mono) WAVE
files that ffmpeg wrote from the same signal with `-c:a pcm_s24le` and
`-c:a pcm_s16le`:

```text
afconvert -f caff -d alac   in24.wav caf-alac24-stereo-afconvert.caf
afconvert -f caff -d alac   in24-51.wav caf-alac24-51-afconvert.caf
afconvert -f caff -d alac   in16-mono.wav caf-alac16-mono-afconvert.caf
afconvert -f caff -d LEI24  in24.wav caf-s24le-stereo-afconvert.caf
afconvert -f caff -d BEF32  in24.wav caf-f32be-stereo-afconvert.caf
afconvert -f caff -d ima4   in16-mono.wav caf-ima4-mono-afconvert.caf
afconvert -f caff -d ulaw   in16-mono.wav caf-ulaw-mono-afconvert.caf
afconvert -f caff -d aac -b 128000 in24.wav caf-aac-stereo-afconvert.caf
```

The AAC file only checks that an unsupported format is reported, not read.
The `afconvert` files carry the `info`, `chan`, `pakt` and `free` chunks and
the ALAC cookie with the channel layout atom that Apple's tools write. The
ffmpeg files hold the frma and alac cookie wrapping, and put `pakt` after
`data`.

## Expected results

`media/container/caf/helpers_test.go` lists the frame count and the SHA-256 of
the interleaved PCM at the native depth for each file.

The hashes come from ffmpeg's decoder, `ffmpeg -i FILE -f s16le|s24le|s32le|f32le|f64le|s8 -`,
and each was checked against `afconvert -f WAVE -d LEI16|LEI24|...`, which
agreed everywhere except two files, one format and one case afconvert could
not convert:

- `caf-alac16-mono-ffmpeg.caf` and `caf-alac16-mono-afconvert.caf`: ffmpeg
  9.0.2 decodes 9,762 of 11,025 frames. It drops the remainder frames from
  a last packet that is already short. afconvert and this package decode all
  11,025 frames, which match the source signal, so the expected hash is
  afconvert's.
- `caf-ima4-mono-afconvert.caf`: ffmpeg 9.0.2 does not open it. afconvert
  decodes it, and the repository's ima4 codec differs from that decode from
  the second 64-frame block, by up to 127 steps. The same difference exists
  in AIFF-C, and the expected hash is this repository's decode, which equals
  its decode of the AIFF-C file of the same payload.
- `caf-s8-mono.caf`: afconvert cannot write 8-bit PCM to WAVE. The hash is
  ffmpeg's.
