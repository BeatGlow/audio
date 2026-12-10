# Matroska AAC fixtures

The regression compares native PCM against FFmpeg 9.0.2 sample windows and checks the float32 waveform path. The sample files contain generated tones only. `*.f32le` holds three interleaved PCM windows, each 128 frames, starting at presentation frames 3072, 6144, and 6912. The tests also check the complete presentation frame count and the native speaker order.

## HE-AAC

The AAC access units were generated with Apple AudioToolbox from synthetic tones, sweeps, and bursts. The three source MP4 files are `he-stereo-48k.m4a`, `hev2-44k.m4a`, and `he-ds-22k.m4a`. The pinned upstream test gives the exact signal and encoder commands, including the downsampled SBR ASC rewrite. [CloudBurrow synthetic fixture generation](https://github.com/cloudburrow/cloudburrow/blob/d3f43ea79c5d2c4585fbca629054e85dedfb11fa/third_party/aac-go/hev2_test.go#L96).

Remux each source with `ffmpeg -i SOURCE -map_metadata -1 -t 0.36 -c copy -write_crc32 0 DEST.mka`, in the order `matroska-aac-he-v1-stereo`, `matroska-aac-he-v2-stereo`, and `matroska-aac-he-v1-downsampled`. For the downsampled mono fixture, change the Matroska `Audio.Channels` value from 2 to 1. Its header byte sequence `9f 81 02 b5 88 40 d5 88 80` becomes `9f 81 01 b5 88 40 d5 88 80`. FFmpeg's AAC decoder duplicates its mono output, so the downsampled mono reference retains its left plane.

The tests also rewrite the HE-v1 and HE-v2 `CodecPrivate` to hierarchical ASC and remove the optional PS sync extension from the HE-v2 fixture. These variants retain the same access units and reference samples.

## AAC-LC

```sh
left='0.27*sin(2*PI*311*t)+0.06*sin(2*PI*8900*t)'
right='0.29*sin(2*PI*700*t)+0.08*sin(2*PI*9400*t)'
ffmpeg -f lavfi -i "aevalsrc=$left:s=44100:d=0.36" -c:a aac -aac_pns 0 -map_metadata -1 matroska-aac-lc-mono.mka
ffmpeg -f lavfi -i "aevalsrc=$left|$right:s=44100:d=0.36" -c:a aac -aac_pns 0 -map_metadata -1 matroska-aac-lc-stereo.mka
```

Decode the full presentation with `ffmpeg -c:a aac -i FIXTURE.mka -f f32le FULL.f32le`. Extract and concatenate the three sample windows in the order above.

## Full parametric stereo conformance

The three [ISO/IEC 14496-26:2024](https://standards.iso.org/iso-iec/14496/-26/ed-2/en/) PS files were fetched by byte range and verified against the SHA-256 and ISO MD5 values in the [pinned download manifest](https://github.com/cloudburrow/cloudburrow/blob/d3f43ea79c5d2c4585fbca629054e85dedfb11fa/internal/isoconformance/isoconformance.go#L76). Remux the three MP4s with `ffmpeg -i SOURCE.mp4 -c copy OUTPUT.mka`. Decode with `audio.NewDecoder` and compare against the corresponding unrestricted (`_ur`) 24-bit WAV. Both MP4 and Matroska produced the exact reference presentation lengths for all three files. The largest sample error was 1.92e-6 at full scale.

| ISO file | PS tool | Frames | SNR |
| --- | --- | ---: | ---: |
| `al_sbr_ps_03` | Mixing procedure B and fine IID | 217,088 | 123.14 dB |
| `al_sbr_ps_04` | IPD and OPD | 217,088 | 125.30 dB |
| `al_sbr_ps_06` | 34-band mode and 20/34-band transitions | 434,176 | 122.50 dB |

The [ISO source media](https://standards.iso.org/iso-iec/14496/-26/ed-2/en/) and its PCM references stay outside the repository.
