# XM reference captures

## FastTracker 2 clone

Use [commit 4618354e61711150848552b9a89bfd2855276e53][ft2]. Apply the
[audit patch](ft2-audit.patch) to a fresh checkout and build with SDL2.
The harness calls the clone's XM loader, tick replayer and WAV mixer
without opening a playback device. It sets linear interpolation in the
active mixer, disables volume ramping, mixes floats at gain 0.5 and
rounds to stereo S16LE
without dither. The [BSD license](../../../../../tracker/xm/LICENSE.ft2) applies to the clone.
The trace records the clone's actual tick start and its
post-tick instrument, sample slot, period, pre-envelope volume and pan.

```sh
git -C "$ft2_source" apply --unidiff-zero "$harness/ft2-audit.patch"
cmake -S "$ft2_source" -B "$ft2_build" -DCMAKE_POLICY_VERSION_MINIMUM=3.5
cmake --build "$ft2_build"
"$ft2_bin" --audit-render "$rate" "$seconds" "$xm" "$out/$id-$rate.csv" "$out/$id-$rate.raw"
```

Use a 600-second cap for full archive renders. The historical Phase 7
prefix audit used 60 seconds for the archive files except ID 167157,
which needed 130. For the OpenMPT suite, use eight seconds and substitute
the numeric fixture IDs from the [suite manifest](../suite.json) in
capture filenames. The renderer stops when the track reaches EOF.

## libxmp and OpenMPT

Use the [Phase 6A libxmp harness](../../baseline-effects/reference/README.md)
and its pinned revision. Set FT2 mode, 100% mix, linear interpolation,
no DSP and volume 50. Extend the harness's 120-second limit to 180 for
the 130-second archive capture. Its mixer has a different stereo
panning law from the FastTracker 2 clone.

Use [libopenmpt 0.8.10][openmpt] r25841 and the
[MOD audit harness](../../mod-verification/reference/README.md) with
linear interpolation, 0 mB gain, 100% separation, no volume ramping, no
dither and no repeat. OpenMPT selects compatibility behavior from the XM tracker
metadata. OpenMPT captures row starts and timing changes through its
public playback API.

```sh
"$libxmp_bin" xm "$rate" "$seconds" 50 "$xm" "$out/$id-$rate.csv" "$out/$id-$rate.raw"
"$openmpt_bin" "$rate" "$seconds" linear 0 "$xm" "$out/$id-$rate.csv" "$out/$id-$rate.raw"
```

The verifier reports each reference's original frame drift. For event
comparison it also recomputes cumulative frames from each tick's BPM and
rounds to BeatGlow's nearest-frame policy. The PCM comparison uses the
rendered timelines directly, with no gain adjustment, alignment shift or
time stretching. Enable `-ft2-wav-timing` for the FastTracker 2 WAV
clock and integer pitch precision. In that mode the verifier compares
against the original reference frame positions.

## Original fixtures

Run `python3 generate-fixtures.py` to create the offline fixtures and
the demo. Use the clone harness to capture three seconds of
`baseline-check.xm` at each rate. Save the CSV as
`baseline-check-<rate>.csv`. Render one second of `calibration.xm`
and retain the first quarter-second as `calibration-<rate>.s16le`.
A quarter-second of stereo 16-bit PCM occupies exactly `rate` bytes.

[ft2]: https://github.com/8bitbubsy/ft2-clone/tree/4618354e61711150848552b9a89bfd2855276e53
[openmpt]: https://lib.openmpt.org/libopenmpt/2026/10/31/security-updates-0.8.10-0.7.22-0.6.31/
