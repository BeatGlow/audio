# WMA Standard fixtures

FFmpeg 9.0.2 generated the tones. The WMA 2 stereo file uses 512-byte
ASF packets so its WMA frames span packet boundaries.

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.35*sin(2*PI*523*t):s=22050:d=0.30:c=mono' \
  -map_metadata -1 -c:a wmav1 -b:a 48k -f asf wma-standard-v1.wma
ffmpeg -f lavfi -i 'aevalsrc=0.35*sin(2*PI*440*t)|0.20*sin(2*PI*880*t):s=44100:d=0.30:c=stereo' \
  -map_metadata -1 -metadata title='WMA Stereo Tones' -metadata artist=BeatGlow \
  -metadata album='WMA Fixtures' -metadata track=3 -c:a wmav2 -b:a 96k -f asf \
  -packet_size 512 wma-standard-v2.wma
ffmpeg -f lavfi -i 'aevalsrc=0.35*sin(2*PI*401*t):s=16000:d=0.30:c=mono' \
  -map_metadata -1 -c:a wmav2 -b:a 24k -f asf wma-standard-noise.wma
```

`wma-standard-reservoir.wma` is a 0.7-second remux from
[WaxFlow's Media Foundation fixture](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/container/asf/testdata/ms-v2-44100-2ch-128k.wma).
Its bit reservoir and variable block lengths come from the Windows encoder.

```sh
ffmpeg -i ms-v2-44100-2ch-128k.wma -t 0.7 -map 0:a -c copy -f asf wma-standard-reservoir.wma
```

Each reference file holds FFmpeg-decoded interleaved float32 PCM.

```sh
ffmpeg -v error -i "$name.wma" -f f32le - | gzip -n > "$name.f32le.gz"
```

FFmpeg drops one more leading frame than BeatGlow, so test comparisons
begin at BeatGlow's second frame. The tests compare every remaining sample
and require the full decoded frame count.

`wma-standard-variable-asf.wma` repackages the seven 557-byte codec blocks
from `wma-standard-v2.wma`. Its three audio media objects contain two, one,
and four blocks, respectively. The last object spans two ASF packets and
its fragment boundary falls inside a codec block. The four ASF packets
have explicit lengths of 1143, 596, 1190, and 1100 bytes. The PCM reference
is the FFmpeg decode of the original fixed-packet fixture, which contains
the same codec blocks in the same order.
