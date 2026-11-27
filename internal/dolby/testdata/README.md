# Dolby decoder fixtures

These fixtures contain only synthesized sine waves. To regenerate them:

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.1*sin(2*PI*300*t)|0.1*sin(2*PI*500*t)|0.1*sin(2*PI*700*t)|0.1*sin(2*PI*90*t)|0.1*sin(2*PI*1100*t)|0.1*sin(2*PI*1300*t):s=48000:c=5.1(side)' -frames:a 2 -c:a ac3 -b:a 384k -f ac3 tones-5.1.ac3
ffmpeg -f lavfi -i 'aevalsrc=0.1*sin(2*PI*300*t)|0.1*sin(2*PI*500*t)|0.1*sin(2*PI*700*t)|0.1*sin(2*PI*1000*t):s=48000:c=4.0' -frames:a 2 -c:a ac3 -b:a 256k -f ac3 tones-4.0.ac3
ffmpeg -f lavfi -i 'aevalsrc=0.1*sin(2*PI*600*t):s=48000:c=mono' -frames:a 2 -c:a eac3 -b:a 96k -f eac3 tone-mono.eac3
```

## E-AC-3 7.1

The two 7.1 fixtures use three 1,536-sample packets at 48 kHz. The
input PCM is signed 16-bit, with samples
`trunc(6000 * sin(2 * pi * frequency * sample_index / 48000))`.
The channel order is L, C, R, Ls, Rs, LFE, Lrs, Rrs, with respective
frequencies 733, 869, 1,009, 1,223, 1,357, 79, 1,499, and 1,637 Hz.

The generator and independent reference decoder use MIT-licensed
OxideAV AC-3 0.0.11 at `d6cf66663135119cf5f2da9604d5fee3909b86c4`,
with oxideav-core 0.1.41 and Rust 1.93.0.
[OxideAV AC-3 source](https://github.com/OxideAV/oxideav-ac3/tree/d6cf66663135119cf5f2da9604d5fee3909b86c4)
and [OxideAV license](https://github.com/OxideAV/oxideav-ac3/blob/d6cf66663135119cf5f2da9604d5fee3909b86c4/LICENSE)

- `tones-7.1-additive.eac3` uses the standard OxideAV encoder at 768 kb/s.
  Each packet contains two 1,536-byte syncframes. The stereo dependent
  syncframe uses map `0x0200` for Lrs and Rrs.
- `tones-7.1-replacement.eac3` uses the same encoder with its scratch
  channel layout configured for 2,292-byte independent and 1,804-byte
  dependent syncframes at 1,024 kb/s. The independent stream uses two
  distinct compatibility surrounds at 3,001 and 3,203 Hz and amplitude
  0.15, with separate transform history. The dependent stream uses
  `acmod=5` and `chanmap=0x1a00`, carrying Ls, Rs, Lrs, and Rrs in that
  order. The encoder uses `EAC3_DISABLE_BLKSW=1` and `compr=0`.
- `tones-7.1-replacement.s16le` contains the unmodified OxideAV
  decoder's interleaved 16-bit PCM in L, C, R, Ls, Rs, LFE, Lrs, Rrs order.
  The test compares every speaker against this reference and checks that
  the compatibility-only surrounds are absent.
