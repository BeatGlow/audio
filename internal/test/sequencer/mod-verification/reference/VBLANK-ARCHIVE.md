# Archival ProTracker PAL VBlank verification

The files below are four-channel `M.K.` modules. Select PAL VBlank explicitly
when playing them. The playback clock comes from the original player setting.

| ID | Module | Bytes | SHA-256 |
| --- | --- | ---: | --- |
| 1 | Frame of Mind by Dascon / Hardline | 121322 | `1c0ab06454d3b8b23a0965b7936935c972e759b7c615ac05e5c2203b3816f26d` |
| 2 | Flutious by Converse / A51 | 341548 | `7251385b5c2752e520db84851babed889c1c82a98b0b2f5f87ea4e0d143c6610` |

- Frame of Mind dates to May 1992. OpenMPT names it in its VBlank timing
  release notes. The module uses `F2F` at zero-based order 7, row 30 and
  `F4F` at order 49, row 63. In VBlank mode the arguments count ticks per
  row. In CIA mode they set the tempo. [Demozoo][frame-credit],
  [OpenMPT release notes][frame-timing], [Modland file][frame-source].
- Converse dated his work on Flutious to May 1996 in sample slot 1. Sample
  slots 6 through 11 direct the listener to select VBlank in ProTracker's
  setup menu. A51 released the track in March 1998. [Aminet release
  notes][flutious-credit], [Modland file][flutious-source].

## Reproduce the comparison

Build the [prepared headless reference][reference] from pinned pt2-clone
commit `00f6b30365cc0885900e4efdfc7f1c770c2ec144`. Set `pt2_bin_dir` to
the directory containing that binary and `audit_dir` to a task directory
under `/Volumes/External/tmp/BeatGlow-audio`.

Run from the repository root.

```sh
corpus="$audit_dir/corpus"
pt="$audit_dir/pt2-captures"
mkdir -p "$corpus" "$pt"
curl -fLSs 'https://modland.com/pub/modules/Protracker/Dascon/frame%20of%20mind.mod' -o "$corpus/1.mod"
curl -fLSs 'https://modland.com/pub/modules/Protracker/Converse/flutious.mod' -o "$corpus/2.mod"

for id in 1 2; do
    for rate in 44100 48000; do
        PT2_CAPTURE_PAL_VBLANK=1 "$pt2_bin_dir/pt2-clone" "$rate" 900 \
            "$corpus/$id.mod" "$pt/$id-$rate.csv" "$pt/$id-$rate.raw" --one-pass
    done
done

TMPDIR=/Volumes/External/tmp go run ./internal/test/sequencer/mod-verification \
    -pal-vblank-fixtures -paula -whole-song -seconds 900 \
    -corpus "$corpus" -references "$pt"
```

The verifier checks the module hashes, tick boundaries, ProTracker state,
Paula register values, and PCM through EOF. The replay produced identical PCM
and terminal traces with 113-frame and 1024-frame reads. Each PCM window
passed with zero alignment delay at both rates.

| Module | Rate (Hz) | Matching ticks | Frames at EOF | PCM RMS error | PCM peak error | Correlation |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Frame of Mind | 44100 | 11723 | 10356171 | 0.00366 | 0.11504 | 0.9997 |
| Frame of Mind | 48000 | 11723 | 11272022 | 0.00355 | 0.14800 | 0.9997 |
| Flutious | 44100 | 5800 | 5123756 | 0.00278 | 0.07839 | 0.9998 |
| Flutious | 48000 | 5800 | 5576877 | 0.00272 | 0.08186 | 0.9998 |

A supplemental render of SLL's Vblank Mission used forced PAL VBlank timing.
Its tick and EOF comparisons matched, and two windows at each rate exceeded
the PCM RMS tolerance. The archive entry identifies the song title. Its
intended playback clock is unconfirmed. [Modland entry][mission].

[frame-credit]: https://demozoo.org/music/152205/
[frame-timing]: https://lib.openmpt.org/libopenmpt/2022/01/30/releases-0.6.1-0.5.16-0.4.29-0.3.37/
[frame-source]: https://modland.com/pub/modules/Protracker/Dascon/frame%20of%20mind.mod
[flutious-credit]: https://aminet.net/mods/misc/a_flutos.readme
[flutious-source]: https://modland.com/pub/modules/Protracker/Converse/flutious.mod
[mission]: https://modland.com/pub/modules/Protracker/SLL/vblank-mission.mod
[reference]: README.md
