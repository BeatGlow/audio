# Impulse Tracker verification

The corpus pins the first ten IT files on [The Mod Archive download chart][chart]
on 2026-11-28. They appear on chart pages two and three. The suite pins the
124 direct IT modules published in the [OpenMPT IT test cases][suite]. The
manifests list URLs and SHA-256 digests. Third-party modules and their PCM
captures stay outside the repository.

## Replay coverage

| Controls | Effects | Fixture examples |
| --- | --- | --- |
| Speed, tempo, and order flow | A, B, C, T, S6, SB, and SE | LoopBreak.it, PatternDelays.it, and tickdelay.it |
| Volume and pan | D, M, N, P, V, W, X, S8, and S91 | GlobalVolume-Macro.it and SmpInsPanSurround.it |
| Pitch slides and modulation | E, F, G, H, I, J, K, L, R, U, Y, S3, S4, and S5 | LinearSlides.it, JxxTicks.it, VibratoDouble.it, and PanbrelloHold.it |
| Sample cursor and note timing | O, Q, SA, SC, and SD | OffsetWithInstr.it, PatternDelaysRetrig.it, and SlideDelay.it |
| Instrument voice actions | S70 through S7C, instrument NNA, and duplicate checks | CarryNNA.it, DNA-NoInstr.it, and cut-carry.it |
| Resonant filter | Z, SF, instrument cutoff and resonance, and filter envelopes | filter-7F.it, flt-env-carry.it, and ZxxSecrets.it |
| Volume column | Volume, pan, fine and regular volume slides, pitch slides, portamento, and vibrato | DoubleSlide.it and VibratoDouble.it |

The player reads the old and new instrument headers, note maps, IT 2.14
and IT 2.15 sample compression, and sample sustain and normal loop flags.
The [playback tests](playback_test.go) exercise waveform output after
a past-note cut and check the tick boundaries of note and row delays.
Embedded MIDI macros can change PCM filter parameters. External MIDI
device output is outside this PCM player.

## Reference captures

Use [it2play at commit dbbfdd00ffc1fa90095c682ec1b1f76945f3ed62][it2play]
and libopenmpt 0.8.10+r25841. it2play is a direct C port of the
Impulse Tracker 2.15 assembly replayer. The harness captures each tick
from its Impulse Tracker WAV writer using legacy integer pitch slides. Use
[the OpenMPT harness](../mod-verification/reference/render-openmpt.c)
with linear interpolation, zero gain adjustment, and no ramping or dither.
Raise its 120-second limit for full IT chart renders. The longest chart
module runs for about 31 minutes.

```sh
clang -O2 -DAUDIODRIVER_SDL -I"$it2" reference/render-it2play.c \
    "$it2"/*.c "$it2"/loaders/*.c "$it2"/loaders/mmcmp/*.c \
    "$it2"/it2drivers/*.c -lm -o "$out/render-it2play"
"$out/render-it2play" "$rate" "$seconds" "$input" "$out/$id-$rate.csv" "$out/$id-$rate.raw"
```

Use the chart's archive ID for both the input filename and the reference
captures. For fixture captures, use the numeric fixture ID from the suite
manifest and set the capture limit to 45 seconds. Use `-seconds 8` with
eight-second captures for a shorter check. The audit verifies every input
hash and compares timing and PCM across 113- and 1024-frame reads at
44.1 and 48 kHz.
The corpus audit also stops at a jump back to a previously played row.
This lets the 31-minute first pass of "Beyond the Network" end at its
explicit restart. The player keeps the native restart behavior by default.

```sh
CGO_ENABLED=0 go run ./internal/test/tracker/it-verification \
    -corpus "$corpus" -it-wav-timing -it2play "$native" -openmpt "$mpt"
CGO_ENABLED=0 go run ./internal/test/tracker/it-verification \
    -suite "$suite" -it-wav-timing -it2play "$suite_native" -openmpt "$suite_mpt"
```

The native WAV profile uses the Impulse Tracker tick clock, fixed-point
sample step, cubic interpolation, gain ramps, and inverted mixer polarity.
The WAV driver uses the first plane of a stereo sample. BeatGlow's normal
profile plays both planes with its usual clock and linear interpolation.
The OpenMPT comparison aligns global polarity for the WAV profile and
reports the remaining timing and PCM differences without gain adjustment.
Add `-require-it2play` to fail when the native timing or PCM falls outside
the comparison limits.

All ten chart modules complete a first pass at 44.1 and 48 kHz. OpenMPT
matches row positions and frames on all 20 chart runs. The seven titles
that it2play loads match its tick positions and frames. The pinned it2play
loader rejects archive IDs 39657 and 39717. Archive ID 189056 uses channel
numbers beyond the original 64-channel IT limit. OpenMPT renders all three.

The 124 fixtures match all 248 it2play tick traces. Of these runs, 244
reach EOF and four reach the 45-second cap across two repeating fixtures,
`InitialNoteMemory.it` and `LoopBreak.it`. At this checkpoint, 209 of the
248 PCM comparisons pass the waveform bounds. With an eight-second cap,
217 pass. The longer runs expose differences in
`CarryCompatGxxPortaWithIns.it`, `DoubleSlideCompatGxx.it`, `JxxTicks.it`, and
`SampleSustainAfterPorta.it`. The chart's number-one track,
[Crossing the astral plane][astralrm], passes the native PCM gate at both
rates. Waveform differences remain on other fixtures and chart titles.

The remaining fixture differences include instrument-mode sample changes
under portamento, filter macros that read the voice's current or previous
volume, empty instrument slots, and note cut and note delay interactions.
`SampleSustainAfterPortaInstrMode.it`, `GlobalVolume-Macro.it`,
`emptyslot.it`, `SCx-Reset.it`, and `tickdelay.it` are examples. The strict
fixture gate stays open even when the tick traces match.

[chart]: https://modarchive.org/index.php?query=tophits&request=view_chart
[astralrm]: https://modarchive.org/index.php?request=view_by_moduleid&query=34143
[suite]: https://wiki.openmpt.org/Development:_Test_Cases/IT
[it2play]: https://github.com/8bitbubsy/it2play/tree/dbbfdd00ffc1fa90095c682ec1b1f76945f3ed62
