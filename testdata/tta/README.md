# TTA fixtures

Every file here was made with FFmpeg 9.0.2 (`ffmpeg -c:a tta`), whose TTA
encoder and decoder are the reference. Each `.tta` file ends with the APEv2
tag with the encoder name that FFmpeg appends.

`pcm.sha256` holds the SHA-256 of the PCM that FFmpeg's decoder gives for each
`.tta` file, in the width of the file (`pcm_u8`, `pcm_s16le` or `pcm_s24le`),
interleaved in the order of the channels in the file:

```sh
ffmpeg -i NAME.tta -c:a pcm_s16le -f s16le - | shasum -a 256
```

`matroska.sha256` does the same for the `matroska-*.mka` files, which are
`ffmpeg -i NAME.tta -c:a copy matroska-NAME.mka` of files with a length that is
a whole number of milliseconds, so that FFmpeg decodes them. Their PCM is the
PCM of the source `.tta` file, which is not kept. `matroska-rounded-length.mka`
is `mono-16-1000.tta` copied the same way. FFmpeg writes no CodecPrivate for TTA
and reads the length of the last frame from the segment duration, which rounds
1000 samples at 44100 Hz up to 23 ms, so FFmpeg cannot decode this file. It
checks that a reader takes the length of the last frame from the bit stream.

The sources are sums of two sines per channel (220 + 137n Hz and its third
harmonic) with a little noise, made by `aevalsrc`:

```sh
ffmpeg -f lavfi -i "aevalsrc=EXPR0|EXPR1|...:s=RATE" -af atrim=end_sample=FRAMES \
  -sample_fmt s16 -c:a tta NAME.tta
# EXPRn: 0.5*sin(2*PI*F*t)+0.2*sin(2*PI*(3F+11)*t)+0.05*(random(n)-0.5), F=220+137n
```

| File | Channels | Bits | Rate | Sample frames | Notes |
| --- | ---: | ---: | ---: | ---: | --- |
| `mono-u8-5000` | 1 | 8 | 22050 | 5000 | `-sample_fmt u8` |
| `mono-16-1000` | 1 | 16 | 44100 | 1000 | One short frame |
| `mono-16-46081` | 1 | 16 | 44100 | 46081 | A full frame of 46080 and one sample |
| `mono-24-7777` | 1 | 24 | 96000 | 7777 | `-sample_fmt s32` |
| `stereo-16-4097` | 2 | 16 | 44100 | 4097 | |
| `stereo-16-92161` | 2 | 16 | 44100 | 92161 | Two full frames and one sample |
| `stereo-24-50155` | 2 | 24 | 48000 | 50155 | Exactly one full frame |
| `stereo-24-50156` | 2 | 24 | 48000 | 50156 | One full frame and one sample |
| `stereo-u8-3001` | 2 | 8 | 8000 | 3001 | |
| `six-16-3000` | 6 | 16 | 48000 | 3000 | |
| `six-16-50157` | 6 | 16 | 48000 | 50157 | One full frame and two samples |
| `six-24-1001` | 6 | 24 | 48000 | 1001 | |
| `six-24-30000` | 6 | 24 | 44100 | 30000 | |
| `stereo-16-extremes` | 2 | 16 | 44100 | 12000 | Full-scale white noise on the left, a square wave on the right that drops to near silence |
| `mono-24-noise` | 1 | 24 | 48000 | 20000 | Full-scale white noise |
| `stereo-16-silence` | 2 | 16 | 48000 | 60000 | Digital silence |

The extreme files:

```sh
ffmpeg -f lavfi -i "aevalsrc=2*random(0)-1|if(lt(mod(n\,400)\,200)\,1\,-1)*if(lt(mod(n\,5000)\,2500)\,1\,0.0005):s=44100" \
  -af atrim=end_sample=12000 -sample_fmt s16 -c:a tta stereo-16-extremes.tta
ffmpeg -f lavfi -i "aevalsrc=2*random(0)-1:s=48000" -af atrim=end_sample=20000 -sample_fmt s32 -c:a tta mono-24-noise.tta
ffmpeg -f lavfi -i "aevalsrc=0|0:s=48000" -af atrim=end_sample=60000 -sample_fmt s16 -c:a tta stereo-16-silence.tta
```

The Matroska sources, with lengths in whole milliseconds, are `mono-16` (4410
frames at 44100 Hz), `stereo-16` (92610 frames at 44100 Hz: two frames and one
of 450), `six-24` (4800 frames at 48000 Hz) and `stereo-u8` (3000 frames at
8000 Hz), made the same way.
