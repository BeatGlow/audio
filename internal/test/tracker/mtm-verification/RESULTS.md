# Phase 7F verification results

The ten ranked MTMs and thirteen playable fixtures rendered at 44.1 and 48 kHz.
Within BeatGlow, the PCM digests and tick traces matched exactly at read
sizes 113 and 1024. The malformed fixtures failed with the expected parser
errors. The Go, lint, Apple Silicon race, and Forgejo checks passed.

## Ranked first passes

The OpenMPT software profile matched every OpenMPT row boundary and first-pass
frame count at both rates. Tragically Techno returns to an earlier order.
The verifier stops at that return after one loop traversal. The ten modules
contain no row with a speed and tempo command together. The timing fixture
exercises the two command orders and the OpenMPT distinction.

| Rank and file | OpenMPT rows | OpenMPT frames at 44.1 kHz | OpenMPT frames at 48 kHz | Earlier queued-capture correlation at 44.1 / 48 kHz |
| --- | ---: | ---: | ---: | ---: |
| 1. `FALL1.MTM` | 768 | 3,479,040 | 3,783,168 | -0.009 / 0.000 |
| 2. `_1MARBLE.MTM` | 1,457 | 6,955,488 | 7,573,230 | 0.007 / 0.000 |
| 3. `FALL3.MTM` | 1,536 | 7,934,976 | 8,635,392 | 0.007 / -0.002 |
| 4. `geomshad.mtm` | 2,720 | 14,283,990 | 15,547,200 | 0.001 / 0.000 |
| 5. `FALL2.MTM` | 1,536 | 7,464,960 | 8,128,512 | -0.003 / -0.002 |
| 6. `FALL5.MTM` | 664 | 2,928,240 | 3,187,200 | 0.000 / 0.000 |
| 7. `AW_WINTR.MTM` | 1,848 | 8,629,488 | 9,392,640 | -0.002 / -0.001 |
| 8. `FALL6.MTM` | 1,088 | 6,717,312 | 7,311,360 | 0.000 / 0.007 |
| 9. `FALL7.MTM` | 832 | 4,402,944 | 4,792,320 | -0.008 / 0.005 |
| 10. `aw_tragc.mtm` | 1,312 | 5,785,920 | 6,297,600 | -0.004 / -0.003 |

The original editor's screen trace matched all observed positions for nine
ranked modules. For Geometric Shadows, the two captures contain 2,714 and
2,712 of 2,720 positions in the same order. The missing observations occur
during the fast rows in the final order. Deep Marble holds its last notes
after the display wraps. Its capture uses the extended stop rule.

## Native register and PCM checks

- Both runs of the clock sweep matched the original's GF1 timer reload for
  all 255 nonzero Fxx values. The largest deviation for the register-marked
  note starts over the sweep was 0.402 ms. The mean absolute deviations were
  0.005 ms at each output rate.
- The volume sweep reproduced all 65 GF1 volume register levels. The
  original editor's 16-bit slot plays through an 8-bit GF1 voice, with E8x
  panning and 9xx offsets applied to the converted samples.
- The first 16 GUS RAM bytes matched the complemented high byte at 17
  source levels across the sample-width fixtures and at 1,967 FALL1.MTM
  voice starts per rate. The chip capture showed a volume ramp before the
  first effect tick. The playback regression checks the settled level with
  an absolute tolerance of 0.01 in normalized PCM.
- The two pitch sweeps matched all 2,016 register writes at each rate,
  covering 1,512 distinct note and finetune combinations. In the first
  615 ms of the pitch-effect fixture, all 252 paired writes at each rate
  matched. These exercise slides, tone portamento, arpeggio and vibrato.
- In that fixture, both GF1 timers expire together 253.44 ms after the
  initial row interrupt. The editor reads both pending bits and services
  timer 2. BeatGlow skips that effect tick and applies the next one on time.
- In Tragically Techno, the first effect timer interrupt on the volume-slide
  row expires 80 microseconds after the row interrupt. The editor writes
  logical volumes 32 and 33 at the next two effect updates, 2,562.87 and
  2,582.32 ms after the first note. At 48 kHz BeatGlow writes the same
  levels at 2,562.56 and 2,582.35 ms. The earlier scheduler let output
  alignment move the interrupt back into the preceding row.
- In the first 82 seconds of FALL1.MTM, 1,961 Go note starts paired with
  editor register writes at each rate. Every frequency register, sample
  start and sample end matched. The largest timing difference between
  paired note starts was 0.69 ms after aligning the first start.
- The direct GF1 tone capture measured 129.637 Hz at both output-rate
  settings. BeatGlow measured 129.654 Hz. The Go tone's RMS level was about
  1.4 percent higher over the measured window.
- The S3M GF1 regression played the existing Ode to Joy fixture with the
  same float32 PCM SHA-256 before and after the shared arithmetic change at
  both output rates.
- The finetune and instrument fixtures show that E5x writes the explicit
  instrument's shared finetune, instrument-only rows can retrigger at the
  current pitch, and EDx can restart at the row boundary and at the delay
  tick. In Frere Jacques at 48 kHz, all 98 note starts paired by channel
  and matched sample address and frequency. The largest timing difference
  was 0.27 ms.

Whole-song native PCM parity remains open. The aligned host-mixer captures
contain fewer samples than their editor traces imply. For example, the
44.1 kHz FALL1.MTM pass is 82.58 seconds in Go and about 82.6 seconds on the
editor display. The onset-aligned mixer capture contains about 78.15 seconds.
The direct chip tap reduces the gap to about 0.7 seconds on the same song.
With the chip driven by the emulated clock, the first 80 seconds of
FALL1.MTM correlated at 0.944 and 0.943 at the two rates using the first
note's register time as the origin. In Frere Jacques, the corrected
instrument handling raised the full-pass chip correlation to 0.690 and
0.685. Staging rounded the odd frequency register value 887 to a step of
444, although the Gravis SDK specifies the low bit as unused. With the
documented step of 443 in the reference capture, Frere Jacques reached
0.981 and 0.977 over 13.32 seconds. These are software capture comparisons
with one constant offset and no per-row alignment.

In Tragically Techno, rounding the nominal 32-voice GF1 clock from
19,293.75 Hz down to 19,293 Hz accumulated about five chip frames of drift
after six seconds. With the fractional clock, the opening tone's measured
windows correlated above 0.994 on the chip stream using one alignment
offset. Full-pass chip correlations were 0.792 at 44.1 kHz and 0.787 at
48 kHz over 134.29 and 134.28 seconds. These still leave differences to
investigate in the later passages.

## Demos

The ranked WAV excerpt plays 24 seconds of FALL1.MTM starting 16 seconds
into the Go render. Frere Jacques plays 13 seconds. The two timing previews
play the same input through the Renaissance and OpenMPT profiles. The
track-reuse preview plays the offset tones and note cut. The verifier checks
both rates and read sizes, checks for clipping, and measures pitches, stereo
sample agreement and silence at the specified points.
