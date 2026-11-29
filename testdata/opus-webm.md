# WebM surround Opus fixtures

FFmpeg 9.0.2 with libopus encoded distinct tones for each speaker in
both files. The 5.1 fixture interleaves VP8 video with 20 ms Opus
packets. The audio-only 7.1 fixture uses 60 ms Opus packets. Both
contain 11,520 output frames at 48 kHz after delay and padding.

Generate the fixtures in a scratch directory. The reference files
contain every 113th output frame from the libopus decode, reordered
from FFmpeg's speaker order to Opus mapping family 1 order.

```sh
surround='0.22*sin(2*PI*400*t)|0.20*sin(2*PI*550*t)|0.18*sin(2*PI*700*t)|0.16*sin(2*PI*75*t)|0.14*sin(2*PI*850*t)|0.12*sin(2*PI*1000*t)'
side='0.10*sin(2*PI*1150*t)|0.08*sin(2*PI*1300*t)'
ffmpeg -f lavfi -i "aevalsrc=$surround:s=48000:d=0.24:c=5.1" \
  -f lavfi -i 'color=size=32x32:rate=25:duration=0.24' -map 0:a -map 1:v \
  -c:a libopus -mapping_family 1 -application lowdelay -frame_duration 20 \
  -b:a 256k -c:v libvpx -fflags +bitexact -map_metadata -1 opus-5-1.webm
ffmpeg -f lavfi -i "aevalsrc=$surround|$side:s=48000:d=0.24:c=7.1" \
  -c:a libopus -mapping_family 1 -application lowdelay -frame_duration 60 \
  -b:a 320k -fflags +bitexact -map_metadata -1 opus-7-1.webm
for stem in opus-5-1 opus-7-1; do
  ffmpeg -c:a libopus -i "$stem.webm" -map 0:a -f f32le "$stem.full.f32le"
done
python3 - <<'PY'
from pathlib import Path
from struct import iter_unpack, pack

for name, order in [
    ("opus-5-1", (0, 2, 1, 4, 5, 3)),
    ("opus-7-1", (0, 2, 1, 6, 7, 4, 5, 3)),
]:
    source = Path(f"{name}.full.f32le").read_bytes()
    frames = list(iter_unpack("<" + "f" * len(order), source))
    reference = b"".join(pack("<f", frame[ch]) for frame in frames[::113] for ch in order)
    Path(f"{name}.f32le").write_bytes(reference)
PY
```
