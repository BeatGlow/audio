# XM archive verification

This audit covers the XM 1.04 PCM baseline with instrument keymaps, sample
panning, forward loops and tick-based volume envelopes. The
[corpus manifest](corpus.json) pins the ten highest-ranked XM filenames in
[The Mod Archive's Most Downloaded chart][chart] on 2026-11-28. It records
the chart and file checksums, archive IDs, native headers, tracker names
and published licenses. The archive files and their PCM captures stay local.

## End-to-end playback checkpoint

All ten pinned modules reach EOF in BeatGlow at both sample rates. The
verifier confirms identical per-rate PCM and replay traces with 113- and
1024-frame reads. This checkpoint adds direct panning and slides,
arpeggio, vibrato and tremolo, fine slides, combined portamento or
vibrato with volume slide, global volume, and delayed notes, cuts and
retriggers. Effect letters with no operation in FastTracker 2 retain
that behavior.

`DEADLOCK.XM` renders for about 4 minutes and 19 seconds. All 14,520
ticks per rate match the FastTracker 2 clone's normalized positions and
channel registers. OpenMPT agrees on all 4,704 rows. At 48 kHz the
clone ends 2,074 frames earlier, and the audio falls outside the fixed
PCM bounds. Full replay parity also requires behavior absent from the
chart, including transport, extended instrument behavior and
envelope release cases.

Use `-archive-id 35280` to verify Deadlock alone. The default corpus
limit is 600 seconds so longer modules can reach their own endings.

## Native flow, instruments and WAV timing

The native options cover restart-order playback, pattern loops and row
delays, the `F00` stop tick, glissando, timed key-off, tremor, multi-note
retrigger, instrument envelopes and fadeout, automatic vibrato, and
bidirectional loops with FastTracker's exclusive-end reflection. Select
`-ft2-wav-timing` to compare the FastTracker 2 WAV clock and pitch at the
output rate.

The verifier now pins all 81 published [OpenMPT XM fixtures][suite].
The suite renders for eight seconds by default so that intentional
loops run a bounded interval. It reports reference mismatches
independently from native command coverage and read-size determinism.
The fixtures and external captures stay local.

## Phase 7 baseline results

These measurements capture the scope at the end of Phase 7, before the
end-to-end playback checkpoint.

All ten files parsed as XM 1.04. At both rates, 113- and 1024-frame reads
produced identical PCM and trace data. The 7,810 comparable ticks per rate
match the FastTracker 2 clone in order, row, tick, normalized output frame,
instrument, sample slot, native period and pre-envelope volume. Libxmp
agrees on all comparable tick positions and normalized output frames.
OpenMPT visits the same rows. The captured PCM retains each reference's
actual clock and mixer output.

The first quarter-second window outside the PCM bounds is shown in seconds
at 44.1 / 48 kHz. The fixed bounds are 0.025 RMS, 0.30 absolute peak and
0.94 correlation for audible windows. Command locations give zero-based
order, pattern and row followed by one-based channel.

| Rank and title | Ticks per rate | FastTracker 2 PCM | First deferred command and location |
| --- | ---: | --- | --- |
| 1. [DEADLOCK.XM][35280] | 0 | No playable PCM | `830` panning, 0/58/0/12 |
| 2. [BUTTERFL.XM][34596] | 95 | 0.250 / 0.500 | `ED3` note delay, 0/0/19/3 |
| 3. [external.xm][66187] | 12 | Within bounds | `850` panning, 0/2/2/2 |
| 4. [sweetdre.xm][62274] | 3 | 0.000 / 0.000 | Volume column `92` fine slide up, 0/6/1/2 |
| 5. [squired.xm][58684] | 0 | No playable PCM | Volume column `CC` panning, 0/4/0/9 |
| 6. [dreams.xm][40503] | 0 | No playable PCM | `810` panning, 0/5/0/3 |
| 7. [sr_sergio_-_trance_e9.xm][193635] | 768 | 0.000 / 0.000 | `850` panning, 2/3/0/10 |
| 8. [jwph_dxfl_decade-spacesynth.xm][202210] | 780 | 0.000 / 0.000 | `E93` retrigger, 2/2/2/6 |
| 9. [radix_-_yuki_satellites.xm][167157] | 6152 | 0.750 / 0.750 | `EC2` delayed note cut, 24/33/2/1 |
| 10. [age.xm][33040] | 0 | No playable PCM | `G40` global volume, 0/0/0/1 |

All six audible prefixes exceeded the bounds against libxmp and OpenMPT.
The first OpenMPT failure is at 4.000 seconds for rank 8 and 0.000 seconds
for the other audible titles at both rates. The largest recorded-frame
drift against the clone was 727 frames at 44.1 kHz and 687 at 48 kHz.
Differences can include mixer behavior, timing and deferred instrument
behavior such as pan envelopes and automatic vibrato. Every song reaches a
deferred command. Full-song and sample-exact compatibility remain open.

## Validation suite and offline fixtures

The first seven entries in the [suite manifest](suite.json) are the
fixtures used at the original Phase 7 checkpoint. Every comparable
FastTracker 2 tick and instrument, sample slot, period and volume
register matched at both rates.

| Validation fixture | Ticks per rate | Outcome |
| --- | ---: | --- |
| NoteOffFadeNoEnv | 54 | Plain note-off matches. The prefix ends at deferred note delay. |
| OffsetRange | 18 | Register trace and EOF match. The first PCM window exceeds peak tolerance. |
| OffsetWithoutNote | 84 | Both OpenMPT renders pass. FastTracker 2 exceeds the bounds in one 48 kHz window. |
| Porta-Pickup | 84 | Target memory survives instrument selection. PCM exceeds bounds. |
| TonePortamentoMemory | 84 | The volume and effect columns share memory. The prefix ends at deferred combined effect `500`. |
| pathead | 96 | The nonstandard pattern-header length loads and reaches EOF. PCM exceeds bounds. |
| porta-offset | 192 | Portamento ignores the offset command. FastTracker 2 PCM passes at 48 kHz. Both independent renders finish 96 frames earlier at 44.1 kHz. |

The original offline fixtures check 8- and 16-bit delta PCM, keymap
selection, malformed input, loop rendering, sample panning, sustained
release and EOF. The FastTracker 2 calibration at both rates uses RMS, peak and correlation bounds of 0.002, 0.006 and 0.9999.
With native WAV timing enabled, the same fixture permits a peak error
of one signed 16-bit PCM count.
The [Phase 6A effect matrix](../baseline-effects/EFFECTS.md) lists the
supported controls. The focused trace covers speed and tempo changes,
pitch slides, tone portamento and shared memory, volume set and slide,
sample offset memory, and a combined jump and pattern break.

The warmed two-voice benchmark on Apple Silicon measured 31 B/op and
1 allocation per 256-frame block, and 118 B/op and 3 allocations per
960-frame block. It still exceeds the zero-allocation target.

## Reproduce and listen

[Capture instructions](reference/README.md) pin the three replay engines
and their mixer settings. Use the archive ID as the input filename.

```sh
CGO_ENABLED=0 go run ./internal/test/tracker/xm-verification \
    -corpus "$corpus" -ft2 "$ft2" -libxmp "$xmp" -openmpt "$mpt"
CGO_ENABLED=0 go run ./internal/test/tracker/xm-verification \
    -suite "$suite" -seconds 8 -ft2 "$suite_ft2" -openmpt "$suite_mpt"
CGO_ENABLED=0 go test ./internal/test/tracker/xm-verification
CGO_ENABLED=0 go test ./internal/test/tracker/xm-verification -run '^$' -bench BenchmarkWarmedXM -benchmem
CGO_ENABLED=0 go run ./internal/test/tracker/xm-verification -demo-out "$out"
```

The demo renders an original six-second XM arrangement of the traditional
melody Korobeiniki with overlapping keymapped 8- and 16-bit PCM voices,
sustained volume envelopes and release, and the baseline XM effects. It
saves each WAV after comparing the two read sizes byte for byte.

[chart]: https://modarchive.org/index.php?query=tophits&request=view_chart
[suite]: https://wiki.openmpt.org/Development:_Test_Cases/XM
[35280]: https://modarchive.org/index.php?request=view_by_moduleid&query=35280
[34596]: https://modarchive.org/index.php?request=view_by_moduleid&query=34596
[66187]: https://modarchive.org/index.php?request=view_by_moduleid&query=66187
[62274]: https://modarchive.org/index.php?request=view_by_moduleid&query=62274
[58684]: https://modarchive.org/index.php?request=view_by_moduleid&query=58684
[40503]: https://modarchive.org/index.php?request=view_by_moduleid&query=40503
[193635]: https://modarchive.org/index.php?request=view_by_moduleid&query=193635
[202210]: https://modarchive.org/index.php?request=view_by_moduleid&query=202210
[167157]: https://modarchive.org/index.php?request=view_by_moduleid&query=167157
[33040]: https://modarchive.org/index.php?request=view_by_moduleid&query=33040
