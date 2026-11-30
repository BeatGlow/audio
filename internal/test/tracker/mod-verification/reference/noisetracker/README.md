# Original NoiseTracker 2.0 register captures

The two authored `N.T.` modules exercise Mahoney and Kaktus's NoiseTracker
2.0 NormalReplay V1.1. The captures use its original 68000 instructions in
[Musashi][musashi] at `313ebf1bd9f4d0d93341eb5ce21fd8a119e9dbdd`. The host
calls the player's entry point once per logical vertical blank and records
the registers it writes. Emulated raster reads advance the player's DMA
wait. The capture measures command behavior and register values. A separate
video timing reference supplies the sample frame interval.

The original [NormalReplay.S][source] has SHA-256
`61fb575df8da24799dc89c7323361c10ab70aa1e3365f091f77162994fc02d72`.
Build [vasm 2.0f][vasm] with `make CPU=m68k SYNTAX=mot` and Musashi
with `make`. Set `scratch` to the task's temporary directory and `source`
to the downloaded assembler file. `vasm` in the commands below is the
path to `vasmm68k_mot` and `musashi` is the built Musashi checkout.

```sh
python3 generate.py "$scratch"
{
    printf '\torg $1000\n\tbra.w mt_init\n\tbra.w mt_music\n'
    printf '\tdc.l mt_speed,mt_counter,mt_songpos,mt_pattpos,mt_samplestarts\n'
    LC_ALL=C awk '/^dc\./ { printf "\t" } { print }' "$source"
} > "$scratch/trace-original.s"
"$vasm" -Fbin -m68000 -o "$scratch/trace-original.bin" "$scratch/trace-original.s"
cc -std=c99 -O2 -I "$musashi" -o "$scratch/run-original" run-original.c \
    "$musashi/m68kcpu.o" "$musashi/m68kops.o" "$musashi/softfloat/softfloat.o" -lm
"$scratch/run-original" "$scratch/trace-original.bin" "$scratch/noise-pitch.mod" 15 \
    > "$scratch/noise-pitch.csv"
"$scratch/run-original" "$scratch/trace-original.bin" "$scratch/noise-flow.mod" 44 \
    > "$scratch/noise-flow.csv"
diff noise-pitch.csv "$scratch/noise-pitch.csv"
diff noise-flow.csv "$scratch/noise-flow.csv"
```

The C harness reports that initialization changes the sample's first four
bytes from `40404040` to `00000000`. Omit the first five silent interrupts
when comparing the original trace to BeatGlow, which starts playback on
the first audible row. The original trace's order and row columns show
the next hardware row, since the advancing cursor runs on tick zero.

`noise-pitch.csv` verifies raw periods, full-byte vibrato memory, and tone
portamento. `noise-flow.csv` verifies `FFF` clamping speed to 31, `F00`
setting speed to one, `Dxx` selecting row zero, restart order 1, and both
LED states after `E20` and `EE1`.

[musashi]: https://github.com/kstenerud/Musashi/tree/313ebf1bd9f4d0d93341eb5ce21fd8a119e9dbdd
[source]: https://github.com/cmatsuoka/tracker-history/blob/b9c07d3a745f49b6efdf767c983ddef24c9522c0/reference/amiga/noisetracker/NormalReplay.S
[vasm]: https://github.com/siemens-mobile-hacks/vasm/tree/v2.0f
