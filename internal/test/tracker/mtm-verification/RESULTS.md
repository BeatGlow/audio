# Phase 7F verification results

The ten ranked MTMs and fifteen native fixtures rendered at 44.1 and 48 kHz.
Within BeatGlow, the PCM digests and tick traces matched exactly at read
sizes 113 and 1024. The malformed fixtures failed with the expected parser
errors. The Go, lint, Apple Silicon race, and Forgejo checks passed.

## Ranked first passes

The OpenMPT software profile matched every OpenMPT row boundary and first-pass
frame count at both rates. Tragically Techno returns to an earlier order.
The verifier stops at that return after one loop traversal. The ten modules
contain no row with a speed and tempo command together. The timing fixture
exercises the two command orders and the OpenMPT distinction.
The OpenMPT-only `short-patterns.mtm` fixture played all 16 rows across two
orders. Renaissance 1.01b did not load the 8- or 32-row file in two runs
each, and loaded the otherwise identical 64-row control in both runs.
The ranked files all have 64 rows per pattern.

The OpenMPT level probe found a 3/8 mix gain at each tested module channel
count from 1 to 32. It also distinguished the header pan from E8x. Using
that gain and panning reduced the short-pattern RMS PCM error from 0.258
to 0.013 at both rates. FALL1.MTM improved from about 0.217 to 0.030. The
Renaissance profile's PCM digests were identical before and after this
software mixing change.

The native comparison below measures stereo correlation before host
resampling. It uses the clocked Staging capture at 19,293.75 Hz with the
unused frequency bit masked. Each run uses a single offset chosen near the
start. The native columns are software-model measurements.

| Rank and file | OpenMPT rows | OpenMPT frames at 44.1 kHz | OpenMPT frames at 48 kHz | Native overlap at 44.1 / 48 kHz (s) | Native correlation at 44.1 / 48 kHz |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1. `FALL1.MTM` | 768 | 3,479,040 | 3,783,168 | 82.50 / 82.50 | 0.953 / 0.943 |
| 2. `_1MARBLE.MTM` | 1,457 | 6,955,488 | 7,573,230 | 161.28 / 161.28 | 0.688 / 0.673 |
| 3. `FALL3.MTM` | 1,536 | 7,934,976 | 8,635,392 | 180.78 / 180.79 | 0.921 / 0.921 |
| 4. `geomshad.mtm` | 2,720 | 14,283,990 | 15,547,200 | 331.69 / 331.69 | 0.522 / 0.519 |
| 5. `FALL2.MTM` | 1,536 | 7,464,960 | 8,128,512 | 172.92 / 172.93 | 0.949 / 0.943 |
| 6. `FALL5.MTM` | 664 | 2,928,240 | 3,187,200 | 67.92 / 67.92 | 0.931 / 0.934 |
| 7. `AW_WINTR.MTM` | 1,848 | 8,629,488 | 9,392,640 | 200.35 / 200.35 | 0.659 / 0.638 |
| 8. `FALL6.MTM` | 1,088 | 6,717,312 | 7,311,360 | 155.85 / 155.85 | 0.902 / 0.911 |
| 9. `FALL7.MTM` | 832 | 4,402,944 | 4,792,320 | 102.14 / 102.14 | 0.930 / 0.916 |
| 10. `aw_tragc.mtm` | 1,312 | 5,785,920 | 6,297,600 | 134.29 / 134.28 | 0.792 / 0.787 |

The fractional-clock screen traces observed 2,715 and 2,713 of 2,720 rows
for Geometric Shadows. Deep Marble observed 1,444 and 1,452 of 1,457 rows.
The screen sampler ran alongside the other captures and missed some rows.
Deep Marble holds its last note after the display wraps, so its capture
uses the extended stop rule. An earlier clocked run observed all Deep
Marble rows. It observed 2,714 and 2,712 positions for Geometric Shadows
in order, with fast rows in the final order missing.

With `--trace-position`, the emulated timer captured all 2,720 Geometric
Shadows positions in order at both rates, followed by the return to order
0, row 0. An earlier trace sampled during register writes and caught one
intermediate counter update as the display changed orders.

## Focused native PCM

| Fixture | Native overlap at 44.1 / 48 kHz (s) | Native correlation at 44.1 / 48 kHz |
| --- | ---: | ---: |
| `adjacent-negative` | 7.76 / 7.78 | 0.430 / 0.422 |
| `adjacent-positive` | 7.76 / 7.76 | 0.478 / 0.472 |
| `clock-sweep` | 42.18 / 42.18 | 0.998 / 0.998 |
| `finetune-memory` | 7.76 / 7.76 | 0.997 / 0.998 |
| `frere-jacques` | 13.32 / 13.32 | 0.983 / 0.983 |
| `harmonics` | 65.43 / 65.43 | 0.718 / 0.719 |
| `instrument-memory` | 7.77 / 7.76 | 0.927 / 0.927 |
| `pitch-effects` | 7.76 / 7.76 | 0.714 / 0.746 |
| `pitch-signed` | 7.76 / 7.76 | 0.875 / 0.875 |
| `pitch-sweep` | 7.76 / 7.76 | 0.808 / 0.807 |
| `polarity-16bit` | 7.76 / 7.76 | 0.99999 / 0.99998 |
| `reuse-offset-loops` | 15.62 / 15.63 | 0.985 / 0.983 |
| `sample-polarity` | 7.76 / 7.76 | 0.99996 / 0.99998 |
| `timing` | 5.55 / 5.54 | 0.998 / 0.998 |
| `volume-sweep` | 15.63 / 15.63 | 0.99974 / 0.99899 |

The adjacent-slot probes are mostly silent after the first two one-shots.
Their short, loud endpoint tails account for a large part of the captured
signal. The interpolation check measures the affected chip frames directly.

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
- The two adjacent-slot probes changed only an unplayed sample following
  the one-shot in GUS RAM. At both rates the original editor's GF1 capture
  changed at the one-shot boundary. BeatGlow now reads the next uploaded
  byte for the final two interpolated chip frames. The regression verifies
  that the changed tail has the expected polarity and leaves the rest of
  the one-shot's PCM intact. The Staging capture also held the endpoint
  sample past the stop within its render batch. Checking the stop state on
  each chip frame in a diagnostic build removed that held tail and retained
  the boundary interpolation. The Gravis SDK describes interpolation across
  the programmed endpoint in section 3.9.
  [Gravis UltraSound Lowlevel ToolKit](https://www.infania.net/misc1/GUS/docs/UltraSound%20Lowlevel%20ToolKit%20v2.22%20%2821%20December%201994%29.pdf#page=46)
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
- In the ranked first passes, 33,351 note starts at each rate paired by
  channel with editor writes. Each pair matched the sample address and
  frequency register. The two extra Geometric Shadows starts at each rate
  were at the start of the next pass. Aligning each song by its first note
  put the largest paired timing difference at 1.275 ms, in Winter Dreams.
- For the thirteen earlier native fixtures, all 3,509 paired note starts at each
  rate matched sample address and effective pitch at the instant of the
  trigger, including the old pitch retained by EDx. Clock Sweep recorded
  one extra note after the first pass at each rate.
- The sample end address also matched in the 1,961 paired FALL1.MTM note
  starts audited through the first 82 seconds. The largest timing
  difference in that window was 0.69 ms.
- The direct GF1 tone capture measured 129.637 Hz at both output-rate
  settings. BeatGlow measured 129.654 Hz. The Go tone's RMS level was about
  1.4 percent higher over the measured window.
- The S3M regression passed all 128 native combinations from its ten ranked
  inputs and 22 fixtures. All PCM digests and native timing results matched
  the Phase 7D audit. The shared comparison tool now reports where OpenMPT
  continued past the native endpoint in `weirdloop.s3m`.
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

At 48 kHz, BeatGlow paired all 7,159 Geometric Shadows note starts with the
editor by channel. Each pair used the same sample address and frequency
register. The two extra editor starts occurred after the first pass. With
the first note as the time origin, paired starts differed by a median of
0.230 ms and up to 1.018 ms. Winter Dreams also matched all 4,406 note
starts on sample address and frequency, with timing differences reaching
1.256 ms.

The editor issues GF1 note starts serially. In a controlled 16-channel
sweep, consecutive starts were about 73 microseconds apart with the pinned
emulated CPU. At 6,000 and 24,000 emulated cycles per millisecond, the same
register writes averaged 121 and 51 microseconds apart, respectively. A
diagnostic that delayed only BeatGlow note starts by the
captured per-note differences improved the 48 kHz Geometric Shadows chip
correlation from 0.519 to 0.855 and Winter Dreams from 0.638 to 0.922. The
diagnostic used timing from each song's reference capture. Applying one
measured delay per row reached 0.725 and 0.777, respectively. Applying the
fixed 73-microsecond spacing from the sweep reached 0.596 and 0.721. The
tests show sensitivity to both row timing and the spacing of writes within
a row. The native Go profile uses its own timer and schedules simultaneous
tracker events at the same frame.

## Demos

The ranked WAV excerpt plays 24 seconds of FALL1.MTM starting 16 seconds
into the Go render. Frere Jacques plays 13 seconds. The two timing previews
play the same input through the Renaissance and OpenMPT profiles. The
track-reuse preview plays the offset tones and note cut. The verifier checks
both rates and read sizes, checks for clipping, and measures pitches, stereo
sample agreement and silence at the specified points.
