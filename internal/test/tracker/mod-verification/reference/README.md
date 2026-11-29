# MOD verifier reference captures

The [ProTracker 2 harness](../../baseline-effects/reference/README.md#protracker-2-pal-cia)
uses clone commit `00f6b30365cc0885900e4efdfc7f1c770c2ec144`. Its config
uses the PAL CIA clock, 100% stereo separation, Paula BLEP and 2x
oversampling, with hardware and LED filters disabled. The verifier
normalizes its cumulative tick intervals to BeatGlow's nearest-frame policy.
For PCM it accounts for the Phase 6A fixed delay of 17 frames at 48 kHz,
scaled to the rate. Delay does not affect trace comparisons.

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

Run both reference binaries for each archive ID at both rates. Use separate
capture directories for the ProTracker clone and each OpenMPT mixer. The
50-second captures extend past every supported prefix in this audit.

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

To regenerate the small offline fixtures, run `python3 generate-fixtures.py`.
Use the ProTracker harness to capture two seconds of `baseline-check.mod`
at each rate and keep each CSV as `baseline-check-<rate>.csv`.
Use the OpenMPT harness in linear mode at 0 mB to render `calibration.mod`
at both rates. Keep the first quarter-second of raw audio as
`calibration-<rate>.s16le`. The fixture is a repeated signed 8-bit waveform
with identical left and right sources, independent of the archive samples.

[openmpt]: https://lib.openmpt.org/libopenmpt/2026/10/31/security-updates-0.8.10-0.7.22-0.6.31/
