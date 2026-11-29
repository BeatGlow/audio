# Vorbis fixtures

The stereo source has independent 500 Hz and 900 Hz tones at 48 kHz.
Its Ogg pages span several granule positions, and its final packet has
discard padding. The WebM fixture remuxes that audio with VP8 video.
Both decode to 17,920 frames. The 5.1 Ogg fixture has 8,160 frames and
a different tone for each speaker.

Generate the files with FFmpeg and Xiph vorbis-tools. The raw PCM
references come from `oggdec` using libvorbis 1.3.7. The 5.1
reference is in Vorbis speaker order.

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.35*sin(2*PI*500*t)|0.20*sin(2*PI*900*t):s=48000:d=0.373:c=stereo' \
  -c:a vorbis -strict experimental -metadata title='Vorbis tones' \
  -metadata artist='BeatGlow fixture' -page_duration 80000 \
  -fflags +bitexact -flags:a +bitexact vorbis-stereo.ogg
ffmpeg -f lavfi -i 'color=size=32x32:rate=25:duration=0.373' -i vorbis-stereo.ogg \
  -map 0:v -map 1:a -c:v libvpx -c:a copy -fflags +bitexact \
  -metadata title='Vorbis tones' -metadata:s:a:0 artist='BeatGlow fixture' vorbis-stereo.webm

ffmpeg -f lavfi -i 'aevalsrc=0.24*sin(2*PI*410*t)|0.23*sin(2*PI*560*t)|0.22*sin(2*PI*710*t)|0.21*sin(2*PI*80*t)|0.20*sin(2*PI*860*t)|0.19*sin(2*PI*1010*t):s=48000:d=0.17:c=5.1' \
  -c:a pcm_s16le tones-51.wav
oggenc -Q -s 31415 -t 'Vorbis 5.1 tones' -a 'BeatGlow fixture' -o vorbis-51.ogg tones-51.wav

oggdec -Q -R -o vorbis-stereo.s16le vorbis-stereo.ogg
oggdec -Q -R -o vorbis-51.s16le vorbis-51.ogg
```
