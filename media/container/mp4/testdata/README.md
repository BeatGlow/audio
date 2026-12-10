# MP4 lossless fixtures

Made with ffmpeg (the expected PCM is ffmpeg's own decode of the same
files). Each decodes to the PCM whose SHA-256 is in `lossless_test.go`:
`s16le` output for the 16-bit file, `s32le` (24-bit samples left-justified) for
the others.

```sh
S1="aevalsrc=0.5*sin(2*PI*440*t)|0.4*sin(2*PI*660*t):s=44100:d=0.4:c=stereo"
S6="aevalsrc=0.3*sin(2*PI*440*t)|0.3*sin(2*PI*550*t)|0.3*sin(2*PI*660*t)|0.2*sin(2*PI*60*t)|0.3*sin(2*PI*770*t)|0.3*sin(2*PI*880*t):s=48000:d=0.3:c=5.1"
F="-fflags +bitexact -flags:a +bitexact"
ffmpeg -v error -y -f lavfi -i "$S1" -c:a flac -sample_fmt s16 $F flac-stereo-16-44100.mp4
ffmpeg -v error -y -f lavfi -i "$S6" -c:a flac -sample_fmt s32 -bits_per_raw_sample 24 $F flac-51-24-48000.mp4
ffmpeg -v error -y -i ../../../../internal/dts/testdata/core-mono-nfe.dts -c copy $F dts-core-mono.mp4
ffmpeg -v error -y -i ../../../../internal/dts/testdata/xll-51.dts -c copy $F dts-xll-51.mp4
ffmpeg -v error -i flac-stereo-16-44100.mp4 -f s16le - | shasum -a 256
ffmpeg -v error -i flac-51-24-48000.mp4 -f s32le - | shasum -a 256
ffmpeg -v error -i dts-xll-51.mp4 -f s32le - | shasum -a 256
```

ffmpeg stores DTS in an `mp4a` entry whose `esds` box has object type 0xA9, and
does not write the `dtsc`, `dtsh`, `dtsl` and `dtse` entries. The tests make
those by rewriting the `mp4a` entry of these files to the other type with a
20-byte `ddts` box ([ETSI TS 102 114](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.06.01_60/ts_102114v010601p.pdf) annex E). The container reads the first
access unit, not `ddts`.

The `fLaC` files have the layout ffmpeg writes: the entry fields, a `dfLa` box
with STREAMINFO as the last metadata block, and one FLAC frame per sample.
