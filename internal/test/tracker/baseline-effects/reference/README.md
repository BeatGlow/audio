# Independent replay tools

The reference tools run outside the Go runtime. The [archive song manifest](../README.md#archive-songs)
lists the unmodified module files and their hashes.

Use libxmp commit [5c63c2f7809dc6f17342df738a3dde5ca65221c9](https://github.com/libxmp/libxmp/tree/5c63c2f7809dc6f17342df738a3dde5ca65221c9)
for XM, S3M and IT sample mode. Build its static library, then build the
trace program against it. The example commands run from this directory.
Use paths outside the production Go runtime for the source, build and output
directories.

```sh
cmake -S "$libxmp_source" -B "$libxmp_build" -DBUILD_SHARED=OFF -DBUILD_STATIC=ON
cmake --build "$libxmp_build"
cc -std=c99 -I"$libxmp_source/include" render-xmp.c "$libxmp_build/libxmp.a" -lm -o "$reference_bin"
```

Run the renderer once at each rate, 44100 and 48000. It uses the corresponding
format personality, linear interpolation, full stereo separation, no DSP
filtering and amplification level 3. Each run writes a CSV and signed 16-bit
little-endian stereo PCM. Name them as shown so `freeze.py` can find them.

| Profile | Seconds | Player volume | Input | Output stem |
| --- | --- | --- | --- | --- |
| XM | 16 | 29 | `../testdata/tgm-tiny_fm.xm` | `xm-$rate` |
| S3M | 18 | 35 | `../testdata/rm-hip_-_ohne_titel.s3m` | `s3m-$rate` |
| IT sample mode | 32 | 30 | `../testdata/dmcjingl.it` | `it-$rate` |

```sh
"$reference_bin" xm "$rate" 16 29 ../testdata/tgm-tiny_fm.xm "$capture/xm-$rate.csv" "$capture/xm-$rate.raw"
```

## ProTracker 2 PAL CIA

Use ProTracker 2 clone commit [00f6b30365cc0885900e4efdfc7f1c770c2ec144](https://github.com/8bitbubsy/pt2-clone/tree/00f6b30365cc0885900e4efdfc7f1c770c2ec144).
On a fresh source copy, rename the GUI entry point `main` in
`src/pt2_main.c` to `pt2GuiMain`, append `render-pt2.c` to
`src/pt2_audio.c`, then build with the clone's CMake target and SDL2 headers
and library. The harness calls the unmodified module loader, tick replayer
and Paula mixer without opening an audio device. Its render uses 100%
stereo separation, disabled hardware and LED filters, Paula BLEP and 2x
oversampling, and the clone's output gain and fixed dither seed.

```sh
"$pt2_bin" "$rate" 18 ../testdata/k0w-rsnd.mod "$capture/pt2-$rate.csv" "$capture/pt2-$rate.raw"
"$ft2_bin" --audit-render 48000 1 ../testdata/tgm-tiny_fm.xm "$capture/xm-ft2-48000.csv" "$capture/xm-ft2-48000.raw"
python3 freeze.py "$capture"
```

## Offline gates

The compressed CSV fixtures contain every tick in each playable archive
excerpt at both rates, including the original reference mix frame and
channel state. The Go tests compare each order, row, tick and output frame.
The ProTracker clone floors accumulated fractional frames, libxmp truncates
each tick, and BeatGlow rounds accumulated frames to the nearest frame.
The tests apply BeatGlow's rounding policy to the references' reported BPM
timeline before comparing event frames. MOD uses the clock latch and
underflow interval from the clone. S3M and IT positions use native order
indices for comparison.

The XM PCM excerpt uses the [pinned FastTracker 2 clone](../../xm-verification/reference/README.md)
because it uses the native square-root stereo panning law. The XM tick
fixtures still come from libxmp. The 12000-frame PCM excerpt starts at the
same position and its tolerances are unchanged. Render the CC0 input with
the clone at 48 kHz, take the first 12000 stereo frames, and scale each
signed 16-bit sample by 0.58 with nearest-integer rounding. The capture
harness uses 0.5 gain and the original BeatGlow fixture uses 0.29.

The PCM excerpt fixtures contain 12000 stereo frames at 48 kHz. Tests
compare full-scale RMS and peak error and waveform correlation. They allow
for the independent engines' BLEP and interpolation kernels, gain ramps
and tuning quantization. The MOD fixture accounts for 17 frames of Paula
startup and oversampling delay. The tests use that fixed correction for
PCM only. The raw audio and reference traces retain their own timelines.

| Profile | BeatGlow excerpt start | RMS error maximum | Peak error maximum | Correlation minimum |
| --- | --- | --- | --- | --- |
| MOD | 0 s | 0.025 | 0.30 | 0.94 |
| XM | 0 s | 0.035 | 0.30 | 0.97 |
| S3M | 0 s | 0.035 | 0.22 | 0.94 |
| IT | 25.18 s | 0.027 | 0.25 | 0.97 |

The archived IT "Panflute" sample has 9900 signed 8-bit source frames. The
reference source bytes decoded by libxmp have SHA-256
`a9de5d92f5827bc7a262884cfd5bb9bf37dac75715014361284fc6f5ed0b788c`.
The Go test compares the decoded bytes to this digest.
