# Matroska lossless fixtures

ALAC in Matroska (`A_ALAC`), made with ffmpeg. CodecPrivate is the 24-byte
ALACSpecificConfig. The expected PCM is ffmpeg's decode, whose SHA-256 is in
`alac_test.go`: `s16le` for the 16-bit file, `s32le` with the 24-bit samples
left-justified for the other.

```sh
S1="aevalsrc=0.5*sin(2*PI*440*t)|0.4*sin(2*PI*660*t):s=44100:d=0.4:c=stereo"
S6="aevalsrc=0.3*sin(2*PI*440*t)|0.3*sin(2*PI*550*t)|0.3*sin(2*PI*660*t)|0.2*sin(2*PI*60*t)|0.3*sin(2*PI*770*t)|0.3*sin(2*PI*880*t):s=48000:d=0.3:c=5.1"
F="-fflags +bitexact -flags:a +bitexact"
ffmpeg -v error -y -f lavfi -i "$S1" -c:a alac -sample_fmt s16p $F alac-stereo-16-44100.mka
ffmpeg -v error -y -f lavfi -i "$S6" -c:a alac -sample_fmt s32p $F alac-51-24-48000.mka
ffmpeg -v error -i alac-stereo-16-44100.mka -f s16le - | shasum -a 256
ffmpeg -v error -i alac-51-24-48000.mka -f s32le - | shasum -a 256
```
