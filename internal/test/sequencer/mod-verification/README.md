# MOD archive verification

This report covers four-channel, 31-sample ProTracker 2 PAL CIA playback
with the `M.K.` and `M!K!` signatures. It uses the ten highest-ranked MOD
downloads from [The Mod
Archive's Most Downloaded chart][chart], captured on 2026-11-28. The
[corpus manifest](corpus.json) pins the chart rank, archive ID, published
license, file signature and SHA-256. Keep the original archive files and
reference captures local. The original small verification fixtures are
included under the repository license.

## Compatibility plan

Start with ProTracker. All ten MODs in the pinned download chart use `M.K.`.
The November 30, 2026 [Modland file index][modland] lists 80,853 `.mod`
files under Protracker, 2,043 under Fasttracker and 1,951 under Soundtracker.
[.mod Sample Master][sample-master] identifies 21,404 entries as NoiseTracker.
These are archive listings and tracker identifications. They give a rough
order for the work, since signatures and tracker identifications can overlap.

1. **Finish ProTracker 2 PAL CIA (`M.K.` and `M!K!`).** Start with `4xy`,
   `E0x`, `5xy` and `EAx`/`EBx`, which cover the first failures in the pinned
   chart. Finish arpeggio, combined effects, tremolo, fine pitch slides,
   glissando, waveform and finetune controls, pattern loops and delay,
   retrigger, note cut and delay, and `EFx` sample inversion. Treat `8xx` and
   demo-sync `E8x` according to the ProTracker profile. Validate tick order,
   effect memory, and competing row commands against the pinned replayer.
   Read both signatures and verify sample offsets after stored patterns.
   Finish DMA reloads and sample swaps at loop boundaries. Preserve the full
   first pass for loops starting at zero. Compare Paula output and LED filter
   changes at 44.1 and 48 kHz. Require full renders of the pinned corpus,
   expected loop or EOF behavior, and PCM within the reference tolerances.
2. **Add NoiseTracker and Amiga VBlank replay.** Distinguish `N.T.` and
   related signatures from ambiguous `M.K.` files. Verify tracker-specific
   `Dxx`, VBlank `Fxx`, restart behavior and initial clock selection. Give
   callers a way to select the profile when the header is ambiguous. Use
   PAL references first and include NTSC when a reference establishes its
   timer and pitch behavior. Rerun the ProTracker corpus with detection on.
3. **Add common PC multichannel MOD.** Generalize the decoder's pattern width
   and voice count for `4CHN`, `6CHN`, `8CHN` and the common `xxCH`/`xxCN`
   signatures while keeping the existing four-channel `Pattern` API.
   Verify each supported width plus PC panning (`8xx` and `E8x` where used),
   extended note ranges, effect memory, software mixing and restart behavior.
   Compare full-song renders to a reference for the tracker that saved them.
   See the [PC multichannel archive check](reference/PC-ARCHIVE.md) for
   the software profile, the corpus, and original tracker differences.
4. **Add 15-sample SoundTracker (`.mod`, `.stk`, `.m15`).** Probe the
   signatureless 600-byte layout using bounded field and length checks.
   Verify false positives against other supported files. Test the stored
   timing byte, early effect mappings and sample loop units against
   version-specific references.
5. **Add StarTrekker and other documented Amiga and Atari variants.** Cover
   `FLT4`/`FLT8` and `EXO4`/`EXO8`, including paired four-channel pattern blocks
   and StarTrekker timing. Verify Oktalyzer and Octalyser on separate fixtures.
   Treat StarTrekker AM instruments and their `.nt`/`.as` sidecars as a
   separate deliverable with its own synthesis reference and a way for
   callers to supply the companion file.
6. **Expand compatibility where the archive justifies it.** Build fixtures
   for eight-channel Mod's Grave files sharing the `M.K.` signature, uncommon
   signatures, ADPCM and delta PCM, and modules that use the rare ProTracker
   `E8x` sample effect. Add layout heuristics with both a specimen that needs
   them and a regression fixture for an ambiguous input. Record the supported
   profiles in the README and CLI checks before changing the broad MOD
   support status.

Each profile needs a pinned reference, complete-song playback through the
registered decoder, a `ba info` codec check, and a representative transcode
and playback check. Keep the existing ProTracker trace and PCM fixtures in
the verifier as the later profiles are added.

## Run the corpus

Download each file from its archive entry and name it `<archive_id>.mod`.
The verifier checks SHA-256 before parsing. It runs each file at 44.1 and
48 kHz and compares the PCM bytes, tick trace and stop reason across
113-frame and 1024-frame reads.

Run the whole-song check against the [one-pass ProTracker captures](reference/README.md).
The Paula mixer is the one used by the registered decoder.

```sh
CGO_ENABLED=0 go run ./internal/test/sequencer/mod-verification \
    -corpus "$corpus" -references "$protracker_captures" \
    -whole-song -paula -seconds 900
```

This command requires reference agreement through EOF. The baseline
diagnostic below prints a comparison of the available prefixes.

```sh
CGO_ENABLED=0 go run ./internal/test/sequencer/mod-verification \
    -corpus "$corpus" \
    -references "$protracker_captures" \
    -openmpt-linear "$openmpt_linear_captures" \
    -openmpt-amiga "$openmpt_amiga_captures"
```

The three reference directories are optional for the baseline diagnostic.
It reports each title's timing, PCM and playback status separately.

## NoiseTracker and VBlank verification

`N.T.` selects the NoiseTracker 2 rules with PAL VBlank timing, as in
OpenMPT. No tracker is known to write `N.T.`: NoiseTracker 1.0, 1.1 and 2.0
all save `M.K.`. `M.K.` and `M!K!` select ProTracker 2 PAL CIA. `mod.NewReplay` follows the header: Paula for Amiga
signatures and the software engine for PC signatures. Pass `mod.WithDialect(mod.NoiseTracker)`
to choose NoiseTracker for an ambiguous `M.K.`, `mod.WithTiming` to select a VBlank clock, or
`mod.WithSoftware` for linear interpolation.
His Master's Noise (`M&K!` and `FEST`) has its own effect and instrument
format. It belongs with the specialized variants in the compatibility plan.

The [NoiseTracker 2 reference](reference/noisetracker/README.md) runs the
original 68000 replayer and captures its raw periods, vibrato memory, speed
limits, pattern breaks, restart and LED filter commands. The generated
`N.T.` fixture also passed `ba info`, stereo WAV transcode and playback.

The pinned ProTracker 2 clone's PAL VBlank capture of `F20` followed by
`F00` gives 29,152 frames at 44.1 kHz and 31,730 at 48 kHz. The Go test
checks both counts. In a prepared reference build, set
`PT2_CAPTURE_PAL_VBLANK=1` to choose that clock. The explicit NTSC profile
uses the nominal 60 Hz display frequency and the NTSC Paula clock. Tests
check its output frame count and rendered pitch.

The [NoiseTracker archive audit](reference/noisetracker/ARCHIVE.md) verifies
seven modules from the tracker author's original release and demo collection.
The [PAL VBlank archive audit](reference/VBLANK-ARCHIVE.md) verifies two
independently identified VBlank songs through EOF, including full-song PCM
against the pinned ProTracker reference at 44.1 and 48 kHz.

## OpenMPT regression fixtures

The [OpenMPT MOD regression suite][cases] supplies 23 four-channel
`M.K.` fixtures. The [fixture manifest](openmpt-fixtures.json) records the
download URLs and SHA-256 digests. Save each download as `<archive_id>.mod`.
The IDs are local to this fixture set.

```sh
python3 - "$fixtures" <<'PY'
import hashlib
import json
from pathlib import Path
import sys
from urllib.request import urlopen

root = Path(sys.argv[1])
root.mkdir(parents=True, exist_ok=True)
manifest = Path("internal/test/sequencer/mod-verification/openmpt-fixtures.json")
for entry in json.loads(manifest.read_text())["modules"]:
    with urlopen(entry["url"], timeout=30) as source:
        data = source.read()
    if hashlib.sha256(data).hexdigest() != entry["sha256"]:
        raise SystemExit(f"unexpected SHA-256 for {entry['filename']}")
    (root / f"{entry['archive_id']}.mod").write_bytes(data)
PY
```

Build the [one-pass ProTracker and libopenmpt references](reference/README.md).
Capture each fixture at both rates.

```sh
mkdir -p "$protracker_captures" "$openmpt_amiga_captures"
for module in "$fixtures"/*.mod; do
    id=${module##*/}
    id=${id%.mod}
    for rate in 44100 48000; do
        out="$protracker_captures/$id-$rate"
        "$pt2_bin_dir/pt2-clone" "$rate" 120 "$module" "$out.csv" "$out.raw" --one-pass
        out="$openmpt_amiga_captures/$id-$rate"
        "$openmpt_bin" "$rate" 120 amiga 0 "$module" "$out.csv" "$out.raw"
    done
done
CGO_ENABLED=0 go run ./internal/test/sequencer/mod-verification \
    -openmpt-fixtures -corpus "$fixtures" -references "$protracker_captures" \
    -openmpt-amiga "$openmpt_amiga_captures" \
    -whole-song -paula -seconds 120
```

At Phase 1 commit `050d249`, 21 fixtures matched through EOF at both rates.
Five fixtures contain samples longer than 65,534 bytes, so this audit sets
the reference limit to the maximum encoded MOD sample length of 131,070
bytes. Two fixtures exposed differences.

| Fixture | Strict Phase 1 comparison |
| --- | --- |
| `PatLoop-Break.mod` | The ProTracker clone's offline exporter stops after 66 ticks. Phase 1 played six more ticks before EOF, still before the fixture's third audible hit. |
| `PTSwapEmpty.mod` | Tick boundaries and registers agree. The clone has a silent left channel on the clap rows and Phase 1 played both channels with a repeatable phase offset. |

With `-openmpt-amiga`, those two fixtures use their published behavior as
the acceptance criterion. `PatLoop-Break.mod` matches the complete OpenMPT
row sequence and plays two bursts followed by the success sample. For
`PTSwapEmpty.mod`, both channels are audible and aligned through all 16
claps, with at most 0.025 RMS difference and at least 0.94 correlation on
each clap. The two fixtures pass at both rates after the replay fixes.
The other 21 fixtures still require the full ProTracker clock, register,
EOF and PCM match. All compared OpenMPT row transitions agree across the
46 fixture and rate combinations. Direct OpenMPT PCM exceeds the
ProTracker tolerance in 44 of those combinations. That comparison is
diagnostic because the players use different clocks and mixers.

## Full-song Paula results from November 30, 2026

All ten pinned `M.K.` modules reach the expected EOF at 44.1 and 48 kHz.
The results match 110,131 reference ticks at each rate, including exact
output frame boundaries, the base replay registers, and the period and
volume written to Paula. The two read sizes produce identical PCM and
stop positions for each song.

Every quarter-second PCM window meets the existing RMS, peak and
correlation limits, with zero alignment shift. Across the 20 full renders,
the highest whole-song RMS error is 0.00727, the highest peak error is
0.16209, and the lowest whole-song correlation is 0.9993.

The focused fixtures check `M!K!` loading with a pattern index above 63,
classic effects, sample swaps at DMA reload boundaries, LED filter changes
and loop inversion. The registered decoder reports `MOD` for untitled
modules in `ba info`. The CLI also transcodes the effects fixture to
48 kHz stereo WAV and plays it through the CoreAudio virtual output.

## Baseline results from November 28, 2026

Every file loads as M.K. All successful tick positions, rounded frame
boundaries, speed, BPM, and channel registers match the pinned ProTracker 2
trace at both rates. The registers cover sample selection, period, volume,
sample offset, initial length and loop range. All ten titles reach deferred
commands before the end of the song. No title qualifies for a full-song
compatibility claim.

PCM bounds are quarter-second RMS error no greater than 0.025, absolute
peak error no greater than 0.30, and correlation at least 0.94 on windows
with reference RMS of at least 0.01. The PCM columns below give the first
out-of-bounds window in seconds at 44.1 / 48 kHz. The command location uses
zero-based order, pattern and row, with one-based channel numbers.

| MOD rank and song | Comparable ticks per rate | ProTracker 2 PCM first failing window | OpenMPT max row-frame drift at 44.1 / 48 kHz | First deferred command, order/pattern/row/channel |
| --- | ---: | --- | --- | --- |
| 1. [space_debris.mod][57925] | 1104 | 1.750 / 7.750 | 29 / 31 | `510` portamento with volume slide, 2/3/56/1 |
| 2. [hymn_to_aurora.mod][99684] | 0 | No playable PCM | No playable rows | `E01` LED filter, 0/0/0/1 |
| 3. [GSLINGER.MOD][42560] | 52 | Silent prefix, within bounds | 1 / 1 | `EA1` fine volume slide, 0/0/4/4 |
| 4. [ELYSIUM.MOD][40475] | 0 | No playable PCM | No playable rows | `E01` LED filter, 0/0/0/1 |
| 5. [dean_-_playing_with_delay.mod][215804] | 10 | 0.000 / 0.000 | 0 / 0 | `4A2` vibrato, 0/0/2/2 |
| 6. [musiklinjen.mod][101789] | 1014 | 0.000 / 0.000 | 26 / 29 | `481` vibrato, 6/4/9/2 |
| 7. [toytitle.mod][63939] | 320 | 0.000 / 0.500 | 8 / 9 | `482` vibrato, 1/11/0/4 |
| 8. [toy_story.mod][76891] | 320 | 0.000 / 0.500 | 8 / 9 | `482` vibrato, 1/11/0/4 |
| 9. [stardstm.mod][59344] | 414 | 0.000 / 1.000 | 11 / 12 | `4C2` vibrato, 1/0/5/3 |
| 10. [purple_motion_-_sundance.mod][171453] | 2452 | 2.750 / 7.500 | 968 / 1403 | `481` vibrato, 9/14/12/2 |

OpenMPT visits the same rows for all playable prefixes. Its per-tick
software clock usually accumulates a small frame difference from the PAL
CIA clock. On Sundance, OpenMPT applies the opening tempo 128 on tick zero.
The ProTracker 2 trace retains 125 for that tick and uses 128 from tick one.
This gives a first row-start difference of 24 or 27 frames, depending on
rate. All seven audible prefixes exceed the existing PCM bounds in at least
one window in each of OpenMPT's two mixer modes, as they do against the
ProTracker capture. The CLI reports the actual error for each mixer.
Matching ProTracker registers localizes those measured discrepancies below
the observed effect registers.

## Offline gates and playable fixture

`baseline-check.mod` independently exercises regular volume and pitch slides,
tone portamento, sample offset and its memory, finetune, speed, tempo,
and combined order jump and pattern break. Its ProTracker 2 traces run
offline at both rates. The Go checks also cover signed PCM and on-disk word
units, malformed data, one-shot silence and EOF, and hard-panned loop PCM.
`calibration.mod` compares an independent OpenMPT linear render at both
rates, with stricter RMS and peak tolerances than the archive audio.
`effects-check.mod` exercises the expanded command set through the end of
the song against the pinned ProTracker reference. It checks the resulting
Paula pitch and volume registers alongside the replayer state.
The [Phase 6A effect matrix](../baseline-effects/EFFECTS.md) lists the
commands in the baseline.

```sh
CGO_ENABLED=0 go run ./internal/test/sequencer/mod-verification -demo-out "$out"
CGO_ENABLED=0 go test ./internal/test/sequencer/mod-verification
CGO_ENABLED=0 go test ./internal/test/sequencer/mod-verification -run '^$' -bench BenchmarkWarmedMOD -benchmem
```

The demo writes the diagnostic clip and a six-and-a-half-second MOD
arrangement of Beethoven's Ode to Joy at both rates. It confirms identical
WAV bytes across the two read sizes. The arrangement uses overlapping PCM
voices, finetune, a forward loop, a percussion one-shot, sample offset,
volume set and slide, both directions of pitch slide, tone portamento,
speed and tempo changes, and a jump with a pattern break.

Four [OpenMPT test files][cases] also ran against the pinned ProTracker 2
reference at 48 kHz with a four-second cap. Tick positions, frames and
channel registers matched throughout the checked prefix for each file.

| Fixture | Matched ticks | First PCM window outside bounds |
| --- | ---: | --- |
| `PatternJump.mod` | 200 | 0.000 s |
| `TempoChange.mod` | 60, through EOF | 0.250 s |
| `ptoffset.mod` | 200 | All windows within bounds |
| `PortaSmpChange.mod` | 200 | 0.000 s. Loop-boundary sample swaps are covered by milestone M5. |

The warmed native MOD benchmark on an Apple M2 (darwin/arm64) measured 0
allocations per 256-frame block (27 B/op) and 1 per 960-frame block
(102 B/op). The 256-frame block meets the zero-allocation target and the
960-frame block still misses it.

[chart]: https://modarchive.org/index.php?query=tophits&request=view_chart
[cases]: https://wiki.openmpt.org/Development:_Test_Cases/MOD
[modland]: https://modland.com/pub/documents/
[sample-master]: https://modsamplemaster.org/stats.php
[57925]: https://modarchive.org/index.php?request=view_by_moduleid&query=57925
[99684]: https://modarchive.org/index.php?request=view_by_moduleid&query=99684
[42560]: https://modarchive.org/index.php?request=view_by_moduleid&query=42560
[40475]: https://modarchive.org/index.php?request=view_by_moduleid&query=40475
[215804]: https://modarchive.org/index.php?request=view_by_moduleid&query=215804
[101789]: https://modarchive.org/index.php?request=view_by_moduleid&query=101789
[63939]: https://modarchive.org/index.php?request=view_by_moduleid&query=63939
[76891]: https://modarchive.org/index.php?request=view_by_moduleid&query=76891
[59344]: https://modarchive.org/index.php?request=view_by_moduleid&query=59344
[171453]: https://modarchive.org/index.php?request=view_by_moduleid&query=171453
