# Dolby decoder fixtures

These fixtures contain only synthesized sine waves. To regenerate them:

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.1*sin(2*PI*300*t)|0.1*sin(2*PI*500*t)|0.1*sin(2*PI*700*t)|0.1*sin(2*PI*90*t)|0.1*sin(2*PI*1100*t)|0.1*sin(2*PI*1300*t):s=48000:c=5.1(side)' -frames:a 2 -c:a ac3 -b:a 384k -f ac3 tones-5.1.ac3
ffmpeg -f lavfi -i 'aevalsrc=0.1*sin(2*PI*300*t)|0.1*sin(2*PI*500*t)|0.1*sin(2*PI*700*t)|0.1*sin(2*PI*1000*t):s=48000:c=4.0' -frames:a 2 -c:a ac3 -b:a 256k -f ac3 tones-4.0.ac3
ffmpeg -f lavfi -i 'aevalsrc=0.1*sin(2*PI*600*t):s=48000:c=mono' -frames:a 2 -c:a eac3 -b:a 96k -f eac3 tone-mono.eac3
```
