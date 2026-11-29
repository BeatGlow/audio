# Ogg and MP4 codec fixtures

FFmpeg 9.0.2 generates two stereo tones and uses the same Opus packets for
the Ogg file and both MP4 variants. The reference contains every 113th
frame of FFmpeg's libopus decode of the Ogg file. All three files present
15,216 frames. The progressive MP4 has an edit list and the fragmented
file uses the `dOps` pre-skip. The Ogg fixture spans several audio pages.

The Ogg FLAC fixture contains 13,980 samples per channel at 44.1 kHz and
24 bits across several Ogg audio pages. The test hashes interleaved, right-justified signed PCM. The
reference hash comes from FFmpeg's lossless decode.

```sh
tones='0.2*sin(2*PI*500*t)|0.1*sin(2*PI*930*t)'
ffmpeg -f lavfi -i "aevalsrc=$tones:s=48000:d=0.317:c=stereo" \
  -c:a libopus -application lowdelay -metadata title='Opus tones' original.opus
ffmpeg -i original.opus -map 0:a -c:a copy -page_duration 80000 opus-stereo.opus
ffmpeg -i original.opus -c:a copy -metadata title='Opus tones' opus-progressive.mp4
ffmpeg -i original.opus -c:a copy -movflags +frag_keyframe+empty_moov \
  -metadata title='Opus tones' opus-fragmented.mp4
ffmpeg -c:a libopus -i original.opus -map 0:a -f f32le opus-full.f32le
ffmpeg -f lavfi -i "aevalsrc=$tones:s=44100:d=0.317:c=stereo" \
  -c:a flac -sample_fmt s32 -bits_per_raw_sample 24 -frame_size 1024 \
  -page_duration 50000 -metadata title='FLAC tones' \
  -f ogg flac-stereo-24.oga
ffmpeg -i flac-stereo-24.oga -map 0:a -c:a pcm_s32le -f s32le flac-full.s32le
python3 - <<'PY'
from hashlib import sha256
from pathlib import Path
from struct import iter_unpack, pack

frames = list(iter_unpack("<ff", Path("opus-full.f32le").read_bytes()))
Path("opus-stereo.f32le").write_bytes(b"".join(pack("<ff", *f) for f in frames[::113]))
flac = iter_unpack("<i", Path("flac-full.s32le").read_bytes())
print(sha256(b"".join(pack("<i", word >> 8) for (word,) in flac)).hexdigest())
PY
```
