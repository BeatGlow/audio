# MOD verifier reference captures

The [ProTracker 2 harness](../../baseline-effects/reference/README.md#protracker-2-pal-cia)
uses clone commit `00f6b30365cc0885900e4efdfc7f1c770c2ec144`. Its config
uses the PAL CIA clock, 100% stereo separation, Paula BLEP and 2x
oversampling. The analog board filters are disabled and the LED filter starts
bypassed. An `E0x` command can change the LED filter during replay. The verifier
rounds cumulative tick boundaries to match BeatGlow's nearest-frame policy.
The linear mix comparison allows for the fixed reference delay of 17 frames
at 48 kHz, scaled to the output rate. The Paula mix comparison uses the
captured frame boundaries directly and applies zero PCM delay.

For whole-song captures, use the same pinned source and apply the headless
capture preparation to a fresh copy. The preparation adds observation of the
actual Paula period and volume writes, including modulation, and exposes the
played position and tempo during ProTracker's MOD2WAV mode.

```sh
python3 prepare-pt2.py "$pt2_source"
cmake -S "$pt2_source" -B "$pt2_build" -DCMAKE_RUNTIME_OUTPUT_DIRECTORY="$pt2_bin_dir"
cmake --build "$pt2_build"
"$pt2_bin_dir/pt2-clone" "$rate" 900 "$corpus/$id.mod" "$pt/$id-$rate.csv" "$pt/$id-$rate.raw" --one-pass
```

Run at 44100 and 48000 Hz for each verified input. `--one-pass` uses the clone's
native MOD2WAV song end, which allows bounded pattern loops. It exits with an
error if the duration cap is reached. The CSV stops at the last played tick.
The raw stereo PCM adds 32 frames to account for mixer delay through EOF.

If the Mod Archive download for `215804` is unavailable, the [Modland
copy][dean-modland] contains an obsolete composer credit in the first sample
name. [Demozoo][dean-credit] records the attribution correction to Dean.
Clearing that name yields the exact file pinned by the corpus manifest.

```sh
python3 - "$modland_file" "$corpus/215804.mod" <<'PY'
import hashlib
from pathlib import Path
import sys

original = Path(sys.argv[1]).read_bytes()
if hashlib.sha256(original).hexdigest() != "2816fe353775af89206b528b6dbf63fa38ee922513d59f362329cf83bcc121cf":
    raise SystemExit("unexpected Modland source hash")
corrected = original[:20] + bytes(22) + original[42:]
if hashlib.sha256(corrected).hexdigest() != "3e4b6f8236747f94d79cfe9ee208260716e1465c532795f10229e054e54c1469":
    raise SystemExit("output does not match the pinned corpus hash")
Path(sys.argv[2]).write_bytes(corrected)
PY
```

Build the second reference with [libopenmpt 0.8.10][openmpt], release r25841.
The Autotools source archive has SHA-256
`976d259288c40cd285771f77d09eff3d02514511d5677ecfcfb53be5013317e2`.
Build the static library and link the small harness. The exact dependencies
can be read from `libopenmpt.la` after the build. On the tested Mac build,
the only external link dependency was Ogg.

```sh
cd "$openmpt"
./configure --disable-shared --enable-static --disable-openmpt123 \
    --disable-examples --disable-tests --disable-doxygen-doc \
    --without-zlib --without-mpg123 --without-vorbis --without-vorbisfile \
    --without-portaudio --without-portaudiocpp --without-sndfile --without-flac
make -j6
cd "$harness_directory"
cc -std=c99 -I"$openmpt" -c render-openmpt.c -o "$harness_object"
c++ "$harness_object" "$openmpt/.libs/libopenmpt.a" $(pkg-config --libs ogg) -o "$openmpt_bin"
```

Use separate capture directories for the ProTracker clone and each OpenMPT
mixer. These commands reproduce the legacy 50-second comparison.

```sh
"$pt2_bin" "$rate" 50 "$corpus/$id.mod" "$pt/$id-$rate.csv" "$pt/$id-$rate.raw"
"$openmpt_bin" "$rate" 50 linear 0 "$corpus/$id.mod" "$linear/$id-$rate.csv" "$linear/$id-$rate.raw"
"$openmpt_bin" "$rate" 50 amiga 0 "$corpus/$id.mod" "$amiga/$id-$rate.csv" "$amiga/$id-$rate.raw"
```

The OpenMPT harness uses automatic tracker detection, 100% separation,
0 mB master gain, no volume ramping, no dither, no repeat and stop at end.
The first mode uses linear interpolation. The second requests unfiltered
Amiga BLEP. It captures the public API's order and row boundaries and any
speed or tempo changes. OpenMPT uses its own playback clock, so published
row-frame differences compare the engines' actual schedules. No PCM time
stretching or per-song alignment is applied. Linear comparisons use no
delay, and Amiga comparisons use a fixed delay of four frames at 44.1 kHz
and five at 48 kHz, measured on the original sine calibration module.

Run `python3 generate-fixtures.py` to regenerate the original MOD fixtures.
Use the original ProTracker harness to capture two seconds of
`baseline-check.mod` at each rate and keep the CSV files as
`baseline-check-<rate>.csv`. Use the prepared one-pass harness for
`effects-check.mod` and compress each CSV with `gzip -n` to
`effects-check-<rate>.csv.gz`. This fixture checks the replayer and audible
registers through EOF. Capture `mixer-check.mod` with the prepared one-pass
harness at both rates and keep the raw PCM, including its 32-frame tail,
compressed with `gzip -n` as `mixer-check-<rate>.s16le.gz`. It exercises a
deferred sample swap, the first pass of a loop starting at sample frame
zero, LED filter switching, and loop inversion.
Use the OpenMPT harness in linear mode at 0 mB to render `calibration.mod`
at both rates. Keep the first quarter-second of raw audio as
`calibration-<rate>.s16le`. The fixture is a repeated signed 8-bit waveform
with identical left and right sources, independent of the archive samples.

[openmpt]: https://lib.openmpt.org/libopenmpt/2026/10/31/security-updates-0.8.10-0.7.22-0.6.31/
[dean-modland]: https://ftp.modland.com/pub/modules/Protracker/Dean/playing%20with%20delay.mod
[dean-credit]: https://demozoo.org/music/232905/
