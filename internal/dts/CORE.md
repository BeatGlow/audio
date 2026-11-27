# DTS Core scalar reconstruction

The DTS Core reader uses [ETSI TS 102 114 V1.6.1 (2019-08)](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.06.01_60/ts_102114v010601p.pdf).
Tables 5-1 and 5-21 describe the headers, Table 5-28 describes the subframe
fields, and Table 5-29 describes the audio data arrays. The synthesis
filterbank follows §C.3.6. Its floating output uses a gain of
√2 / 65,536 to match the scale of the reference PCM.

The scalar decoder supports normal mono and left/right stereo Core packets with non-perfect
reconstruction, no channel or frequency extensions, and no high-frequency
VQ or ADPCM. It supports linear allocation and seven-bit scale indices,
zero transient mode, and signed scalar quanta (NFE). The decoder keeps the
synthesis history across packets, and returns normalized Float32 PCM.
Core-dependent XLL needs exact integer Core reconstruction and remains
unsupported.

The numerical arrays in core_tables.go were transcribed from the published
rows of the ETSI document. The document SHA-256 is
`29f9e50575e48bfe55222c5f004088af379bc9a6c65274ed975a81dca10647ba`.
The Q22 lossy quantization steps use §D.2.1. The 125 valid §D.1.2 seven-bit
scale values packed as little-endian uint32 have SHA-256
`1c0c8b8d4e7adffbebd79354747e8937db6ecb8e6b2df141724eb2d284b88e4b`.
The 512 §D.8 non-perfect FIR taps packed as little-endian binary64 have
SHA-256 `55be899abd44800adde521095808e861a2f1b1aa95a73b27b0b8213a1cbd92b1`.
Annex D.10 does not include the numerical values for the two omitted
codebooks. FFmpeg is an external fixture generator and validation tool.

## Synthetic reference

Each fixture and reference contains six frames of 512 samples. The mono
fixture has a 300 Hz tone at 48 kHz and 1,536 kb/s. The stereo fixture
has distinct left and right tones at 440 Hz and 930 Hz, respectively,
at 24 kHz and 768 kb/s. The PCM references contain little-endian
binary32 samples in channel-interleaved order. FFmpeg 9.0.2 generated
these files with the following commands.

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.15*sin(2*PI*300*t):s=48000:c=mono' -frames:a 6 -c:a dca -strict -2 -b:a 1536000 -f dts core-mono-nfe.dts
ffmpeg -i core-mono-nfe.dts -c:a pcm_f32le -f f32le core-mono-nfe.f32le
ffmpeg -f lavfi -i 'aevalsrc=0.15*sin(2*PI*440*t)|0.15*sin(2*PI*930*t):s=24000:c=stereo' -frames:a 6 -c:a dca -strict -2 -b:a 768000 -f dts core-stereo-nfe.dts
ffmpeg -i core-stereo-nfe.dts -c:a pcm_f32le -f f32le core-stereo-nfe.f32le
```
