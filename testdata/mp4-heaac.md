# MP4 HE-AAC fixtures

These fixtures remux the synthetic tones in the [Matroska AAC fixtures](matroska-aac.md). The decoder test verifies the output rate and speaker layout, counts all presented frames, and compares sample windows with FFmpeg 9.0.2. It also verifies stereo peaks through the file waveform API.

Generate the four MP4 files from this directory.

```sh
ffmpeg -i matroska-aac-he-v1-stereo.mka -map 0:a -c:a copy \
  -movie_timescale 441000 mp4-aac-he-v1-stereo.m4a
ffmpeg -i matroska-aac-he-v1-downsampled.mka -map 0:a -c:a copy \
  -movie_timescale 441000 mp4-aac-he-v1-downsampled.m4a
ffmpeg -i matroska-aac-he-v2-stereo.mka -map 0:a -c:a copy \
  -movie_timescale 441000 mp4-aac-he-v2-edited.m4a
ffmpeg -i matroska-aac-he-v2-stereo.mka -map 0:a -c:a copy \
  -movflags +empty_moov+default_base_moof+frag_keyframe mp4-aac-he-v2-fragmented.mp4
```

For `mp4-aac-he-v2-edited.m4a`, set the version-zero `mdhd` timescale to 22050 and its duration to 9216. Set every `stts` sample delta to 1024. In the sole version-zero `elst` entry, set the segment duration to 150470 movie ticks and the start to 1500 media ticks. Retain the 441000 Hz movie timescale. This presents 15047 samples at 44100 Hz after 3000 samples of pre-roll. Rounding the duration to media ticks first would add one PCM sample.

Decode each file with `ffmpeg -ignore_editlist 1 -c:a aac -i FILE -f f32le RAW`. The reference contains three concatenated windows of 128 interleaved stereo frames. Take them from the raw PCM at each file's lead-in plus presentation frame 0, 3072, and 256 frames before the presented end.

| Fixture | Lead-in (PCM frames) | Presented PCM frames |
| --- | ---: | ---: |
| `mp4-aac-he-v1-stereo.m4a` | 2112 | 18336 |
| `mp4-aac-he-v1-downsampled.m4a` | 2117 | 7090 |
| `mp4-aac-he-v2-edited.m4a` | 3000 | 15047 |
| `mp4-aac-he-v2-fragmented.mp4` | 0 | 18415 |

The test also rewrites the HE-v1 ASC from `131056e598` to `2b11880000` to signal SBR hierarchically. For the implicit HE-v2 variants it replaces `138856e5a54880` with `13880000000000`. This preserves the AAC-LC core rate of 22050 Hz in the header and leaves SBR and PS discovery to the access units.
