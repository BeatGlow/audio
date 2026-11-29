# AAC-LC 5.1 fixture

FFmpeg 9.0.2 generated `aac-lc-51.m4a` from synthesized tones. Each speaker in
48 kHz 5.1 WAVE order plays for 160 ms in sequence. The 60 Hz LFE tone is
within the encoder's LFE passband. The resulting progressive MP4 has AAC
channel configuration 6 and presents 46,080 frames after its edit list.

Run the following from the repository root.

```sh
tones='0.5*sin(2*PI*400*t)*between(t\,0.00\,0.16)'
tones="$tones"'|0.5*sin(2*PI*500*t)*between(t\,0.16\,0.32)'
tones="$tones"'|0.5*sin(2*PI*600*t)*between(t\,0.32\,0.48)'
tones="$tones"'|0.5*sin(2*PI*60*t)*between(t\,0.48\,0.64)'
tones="$tones"'|0.5*sin(2*PI*700*t)*between(t\,0.64\,0.80)'
tones="$tones"'|0.5*sin(2*PI*800*t)*between(t\,0.80\,0.96)'
ffmpeg -v error -f lavfi -i "aevalsrc=${tones}:s=48000:d=0.96:c=5.1" \
  -c:a aac -profile:a aac_low -b:a 256k -fflags +bitexact \
  -flags:a +bitexact -movflags +faststart testdata/aac-lc-51.m4a
```
