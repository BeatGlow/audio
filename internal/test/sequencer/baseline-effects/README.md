# Baseline effects

The demo plays excerpts from four songs distributed by The Mod Archive.
It reads the original tracker files with their samples and pattern commands.
The console reports each excerpt's profile and the tick-zero timestamp of
selected native effects. The Korobeiniki arrangement follows the archive
excerpts and exercises the earlier authoring, synth and sequencer features.

```sh
CGO_ENABLED=0 go run ./internal/test/sequencer/baseline-effects
CGO_ENABLED=0 go run ./internal/test/sequencer/baseline-effects -out baseline.wav
CGO_ENABLED=0 go run ./internal/test/sequencer/baseline-effects -format it
```

Use `-native-only` for the four archive excerpts. The combined playlist
includes the [authored coverage checklist](../author-and-play/README.md#coverage-checklist).
Pass `-sample clip.wav -root-hz 220` to hear a file-backed PCM lead in that
arrangement. Live playback uses the default output, and WAV output is stereo
16-bit PCM at 48 kHz.

See the [supported profiles and effect matrix](EFFECTS.md).

## Archive songs

These files are byte-for-byte copies of the archive downloads. Each entry
lists [CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/).

| Demo start | Song and artist | Archive | SHA-256 |
| --- | --- | --- | --- |
| 0:00 | robotsound by k0wax | [k0w-rsnd.mod](https://modarchive.org/index.php?request=view_by_moduleid&query=168066) | `0c5cfb456c163a141bfa733792946eb7012c622ae79292c505c748a546c27e0b` |
| 0:18 | Tiny FM Tune by The Goofy-Mouse | [tgm-tiny_fm.xm](https://modarchive.org/index.php?request=view_by_moduleid&query=209771) | `68b508807265bc9c2535ca1e31ca2946788d684616b25b56deccb76098bd56a5` |
| 0:34 | Ohne Titel by RepellantMold and vf_hip | [rm-hip_-_ohne_titel.s3m](https://modarchive.org/index.php?request=view_by_moduleid&query=202228) | `f44d310ecc44880658362c24c058490cf5ae2ef6f1c4c9504ed74b55b44a34b7` |
| 0:52 | Jingle Bells by DrMcCoy | [dmcjingl.it](https://modarchive.org/index.php?request=view_by_moduleid&query=39653) | `422a824658432c1826d1f55f6cbfe607198a9c387a9ad67d802d7de01e04b9a3` |

## Listening points

Time is relative to each excerpt at 48 kHz. Playable order indices and rows
are zero-based. Channel numbers match the trackers' one-based display.

| Profile | Time | Order, row | Native effect and channel |
| --- | --- | --- | --- |
| M.K. ProTracker 2 PAL CIA | 9.000 s | 1, 11 | `A0A` volume slide down, channel 1 |
| M.K. ProTracker 2 PAL CIA | 15.240 s | 1, 63 | `204` pitch slide down, channel 4 |
| XM 1.04 PCM | 0.000 s | 0, 0 | `F05` set speed, channel 2 |
| XM 1.04 PCM | 2.434 s | 0, 22 | `902` start sample at offset, channel 2 |
| XM 1.04 PCM | 4.978 s | 0, 45 | `C11` set volume, channel 9 |
| S3M PCM | 0.640 s | 0, 8 | `D08` volume slide down, channel 1 |
| S3M PCM | 9.920 s | 1, 60 | `F0F` pitch slide up, channel 1 |
| S3M PCM | 10.080 s | 1, 62 | `E0F` pitch slide down, channel 1 |
| IT PCM sample mode | 2.700 s | 0, 15 | `C00` break to the next pattern, channel 1 |
| IT PCM sample mode | 25.200 s | 2, 60 | `E09` pitch slide down, channel 1 |
