# Matroska AC-3 and E-AC-3 fixtures

The stereo AC-3 file plays a 440 Hz tone on the left and a later 660 Hz tone
on the right. The 5.1 E-AC-3 file plays the same front tones and adds a 60 Hz
LFE tone between them. Both use synthesized PCM at 48 kHz. After the Matroska
discard padding is applied, the reference decode yields 18,176 stereo and
22,784 5.1 frames respectively.

```sh
left='0.5*sin(2*PI*440*t)*between(t\,0.00\,0.12)'
right='0.5*sin(2*PI*660*t)*between(t\,0.24\,0.36)'
lfe='0.5*sin(2*PI*60*t)*between(t\,0.12\,0.24)'
ffmpeg -nostdin -v error -f lavfi -i "aevalsrc=${left}|${right}:s=48000:d=0.384:c=stereo" \
  -c:a ac3 -b:a 192k -fflags +bitexact -flags:a +bitexact testdata/matroska-ac3.mka
ffmpeg -nostdin -v error -f lavfi -i "aevalsrc=${left}|${right}|0|${lfe}|0|0:s=48000:d=0.480:c=5.1(side)" \
  -c:a eac3 -b:a 384k -fflags +bitexact -flags:a +bitexact testdata/matroska-eac3.mka
```

## E-AC-3 dependent substream

The 7.1 Matroska sample remuxes the three replacement-speaker packets
documented in [the Dolby fixture notes](../internal/dolby/testdata/README.md).
Each packet preserves the independent and dependent syncframe together.

```sh
ffmpeg -nostdin -v error -fflags +bitexact -f eac3 \
  -i internal/dolby/testdata/tones-7.1-replacement.eac3 \
  -c:a copy -fflags +bitexact testdata/matroska-eac3-71.mka
```
