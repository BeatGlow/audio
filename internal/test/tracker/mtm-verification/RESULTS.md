# Phase 7F verification results

The ten ranked MTMs and twenty native fixtures rendered at 44.1 and 48 kHz.
Within BeatGlow, the PCM digests and tick traces matched exactly at read
sizes 113 and 1024. The malformed fixtures failed with the expected parser
errors.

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

Switching from rounded whole MOD periods to OpenMPT's quarter-period
table reduced the PCM error on all ten songs at both rates. RMS errors
below use the linear OpenMPT capture and the full first pass at 48 kHz.

| File | Rounded periods | Table periods | Table periods and vibrato |
| --- | ---: | ---: | ---: |
| `FALL1.MTM` | 0.02998 | 0.00336 | 0.00336 |
| `_1MARBLE.MTM` | 0.04353 | 0.00872 | 0.00008 |
| `FALL3.MTM` | 0.02366 | 0.00849 | 0.00611 |
| `geomshad.mtm` | 0.07914 | 0.02215 | 0.00064 |
| `FALL2.MTM` | 0.03056 | 0.00608 | 0.00332 |
| `FALL5.MTM` | 0.03933 | 0.00435 | 0.00145 |
| `AW_WINTR.MTM` | 0.13045 | 0.02174 | 0.00129 |
| `FALL6.MTM` | 0.02529 | 0.00464 | 0.00380 |
| `FALL7.MTM` | 0.02885 | 0.00437 | 0.00437 |
| `aw_tragc.mtm` | 0.10469 | 0.00081 | 0.00081 |

The vibrato probe measured a base period of 762, and periods of 753, 751,
757 and 766 on the last four ticks of the 493 row. The first two ticks of
the following 400 row both used 773. Geometric Shadows and Winter Dreams
had no remaining quarter-second windows outside the reporting threshold at
either rate. The finetuned slide and vibrato regressions compare rendered
samples with the pinned OpenMPT build at both rates within 40 and 64 S16
units, respectively.

For E5x, the OpenMPT fixture matches when a note updates the selected
sample's unsigned finetune. Later channels selecting that sample pick up
the change. An instrument without a note leaves its tuning alone in this
profile. The fixture's RMS error dropped from 0.257323 to 0.000012 at both
rates. The regression checks stereo samples within 32 S16 units and
requires a restart to reproduce the opening PCM exactly.

OpenMPT's 9xx counts decoded sample frames. It wraps an offset at or after
the sample's loop end into the loop, and E9x retriggers only on tick x.
The software `reuse-offset-loops` fixture dropped from 0.025694 RMS to
0.000007 at both rates. All ten ranked songs now have no flagged PCM
windows at either rate. The focused PCM regression uses a ramp to
distinguish offsets in a 16-bit sample and a short pulse to verify a
single retrigger.

The OpenMPT sample-selection probe plays two constant samples of opposite
polarity. An instrument-only row changes the gain and leaves the current
sample playing until a note selects the pending sample. A 3xx or 5xy note
keeps the current sample. EDx and E9x retrigger the current sample at tick
x, and an explicit note on an EDx row sounds from tick zero. A 9xx without
a note wraps and moves the active cursor without starting a new voice.
With these changes `instrument-memory` drops from 0.144909 RMS to 0.000011
at both rates, and `porta-command-memory` drops from 0.123430 to about
0.001214. Both now have zero flagged OpenMPT windows.

OpenMPT shares the previous nonzero effect parameter with 500, 600 and
A00. In Modulation Memory, 600 recalls the preceding 480 and increases the
volume on later ticks. In Frere Jacques, a pitch slide immediately after
037 starts at the last arpeggiated pitch. Using those rules clears the
remaining flagged windows in both fixtures.

| Fixture | RMS before at 44.1 / 48 kHz | RMS after at 44.1 / 48 kHz |
| --- | ---: | ---: |
| `frere-jacques.mtm` | 0.08156 / 0.08153 | 0.00134 / 0.00134 |
| `modulation-memory.mtm` | 0.05540 / 0.05540 | 0.00526 / 0.00526 |

All 62 OpenMPT first-pass comparisons match the frame count and row trace
with zero flagged PCM windows. The verifier checks each quarter-second
window against RMS 0.025, peak error 0.30, and correlation 0.94 where the
reference RMS is at least 0.01. These are the existing tracker bounds.
The native profile retains identical PCM digests for the 60 ranked and
fixture renders across the software effect changes.

The native comparison uses the direct Staging GF1 stream, with the
19,293.75 Hz chip clock and the unused frequency bit masked. The verifier
resamples the reference stream to 44.1 or 48 kHz and aligns each run once
at the opening onset. These correlations measure agreement with Staging's
digital mix. Hardware line-out remains unmeasured.

| Rank and file | OpenMPT rows | OpenMPT frames at 44.1 kHz | OpenMPT frames at 48 kHz | Native overlap at 44.1 / 48 kHz (s) | Native correlation at 44.1 / 48 kHz |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1. `FALL1.MTM` | 768 | 3,479,040 | 3,783,168 | 82.52 / 82.50 | 0.931 / 0.932 |
| 2. `_1MARBLE.MTM` | 1,457 | 6,955,488 | 7,573,230 | 161.28 / 161.28 | 0.706 / 0.683 |
| 3. `FALL3.MTM` | 1,536 | 7,934,976 | 8,635,392 | 180.79 / 180.79 | 0.887 / 0.892 |
| 4. `geomshad.mtm` | 2,720 | 14,283,990 | 15,547,200 | 331.69 / 331.69 | 0.646 / 0.657 |
| 5. `FALL2.MTM` | 1,536 | 7,464,960 | 8,128,512 | 172.92 / 172.92 | 0.940 / 0.941 |
| 6. `FALL5.MTM` | 664 | 2,928,240 | 3,187,200 | 67.92 / 67.92 | 0.935 / 0.935 |
| 7. `AW_WINTR.MTM` | 1,848 | 8,629,488 | 9,392,640 | 200.30 / 200.30 | 0.677 / 0.677 |
| 8. `FALL6.MTM` | 1,088 | 6,717,312 | 7,311,360 | 155.85 / 155.85 | 0.864 / 0.856 |
| 9. `FALL7.MTM` | 832 | 4,402,944 | 4,792,320 | 102.14 / 102.14 | 0.932 / 0.928 |
| 10. `aw_tragc.mtm` | 1,312 | 5,785,920 | 6,297,600 | 134.28 / 134.28 | 0.754 / 0.793 |

The emulator position trace covered every first-pass order and row in
the ranked corpus and all twenty native fixtures at both rates. This
includes all 2,720 positions in Geometric Shadows and all 1,457 in Deep
Marble. The trace samples the editor's display counters on the emulated
clock. In the per-frame-stop rerun, the maximum display-row delta ranged
from 633 to 736 frames across the ranked comparisons. The displayed
endpoint yielded first-pass lengths between 17.5 ms shorter and 125.7 ms
longer in BeatGlow. The capture detects the stop through screen polling.
Use the GF1 writes to measure the timing of audible events.

## Focused native PCM

| Fixture | Native overlap at 44.1 / 48 kHz (s) | Native correlation at 44.1 / 48 kHz |
| --- | ---: | ---: |
| `adjacent-negative` | 7.76 / 7.76 | 0.427 / 0.429 |
| `adjacent-positive` | 7.76 / 7.76 | 0.424 / 0.424 |
| `clock-sweep` | 42.18 / 42.18 | 0.999 / 0.999 |
| `finetune-memory` | 7.77 / 7.76 | 0.998 / 0.998 |
| `frere-jacques` | 13.33 / 13.33 | 0.942 / 0.938 |
| `harmonics` | 65.43 / 65.42 | 0.731 / 0.734 |
| `instrument-memory` | 7.76 / 7.77 | 0.929 / 0.928 |
| `low-slide` | 7.76 / 7.76 | 0.996 / 0.996 |
| `modulation-memory` | 7.76 / 7.77 | 0.630 / 0.663 |
| `pan-sweep` | 7.76 / 7.76 | 0.993 / 0.993 |
| `pitch-effects` | 7.76 / 7.76 | 0.792 / 0.705 |
| `pitch-signed` | 7.76 / 7.76 | 0.866 / 0.868 |
| `pitch-sweep` | 7.77 / 7.77 | 0.807 / 0.805 |
| `polarity-16bit` | 7.76 / 7.76 | 0.99999 / 0.99998 |
| `porta-command-memory` | 7.76 / 7.76 | 0.978 / 0.966 |
| `porta-target-memory` | 7.76 / 7.77 | 0.685 / 0.685 |
| `reuse-offset-loops` | 15.63 / 15.63 | 0.996 / 0.994 |
| `sample-polarity` | 7.76 / 7.76 | 0.99999 / 0.99999 |
| `timing` | 5.55 / 5.54 | 0.999 / 0.999 |
| `volume-sweep` | 15.63 / 15.64 | 0.999 / 0.99965 |

The adjacent-slot probes are mostly silent after the first two one-shots.
Their short, loud endpoint tails account for a large part of the captured
signal. The interpolation check measures the affected chip frames directly.

### Balance across the GF1 models

The pan sweep holds the same sample through all sixteen E8x positions at
two logical volumes. The original editor writes all sixteen position
values in both passes. BeatGlow uses the GF1-compatible logarithmic
attenuation offsets from table 7-7 of the AMD programmer's guide.
[AMD InterWave Programmer's Guide](https://github.com/dosbox-staging/dosbox-staging/files/4768207/InterWave.IC.Am78C201.Programmers.Guide.v2.SDK.1996.pdf)

At E81, the far channel carries 0.256 of the hard-left level at the higher
volume in BeatGlow, 0.112 in regular Staging, and 0.067 in 86Box. Staging
reaches 0.258 with the documented offsets applied to the chip volume
register. Across both channels, sixteen positions and two volumes, the
largest difference between BeatGlow and Staging falls from 0.192 to
0.043 of the hard-left level. This variant retains Staging's logarithmic
volume conversion. The regression checks each normalized gain against
the documented attenuation curve within 0.05.

With the documented pan offsets in the capture and each measured note
start applied to the diagnostic render, whole first-pass chip PCM
correlated at 0.996 and 0.999 for FALL1, 0.984 at both rates for Geometric
Shadows, and 0.997 and 0.998 for Winter Dreams. The six runs use the same
first-voice-write alignment as the timing comparison below. They still
use Staging's timer and mixer.

### One-shot endpoint across the GF1 models

The 86Box run agrees with the per-frame-stop Staging run and BeatGlow.
Changing the next slot changes the last two sounding chip frames, then
the voice goes silent. The table divides each tail sample by the
one-shot's settled level to account for the mixers' different gain units.

| Reference | Next byte 24 | Next byte 232 |
| --- | --- | --- |
| Staging with per-frame stop | -0.575, -3.464 | 2.133, 4.210 |
| 86Box | -0.556, -3.456 | 2.171, 4.241 |
| BeatGlow | -0.575, -3.463 | 2.133, 4.209 |

The chip-frame regression requires both normalized tail samples to be
within 0.05 of the corrected Staging capture and checks silence
immediately after the boundary. The existing output-rate regression
also checks that an unused slot changes PCM only near the boundary.

Across both probes and both output rates, one-shot RMS error fell from
0.0084-0.0086 to 0.0002-0.0006 with the per-frame stop capture. Stereo
correlation rose from 0.424-0.429 to 0.989-0.999. The comparison uses
one onset offset for each first pass and includes both one-shots.
FALL1.MTM still correlates around 0.93 with either capture, so this
change explains the endpoint probe's largest discrepancy.

All 58 per-frame captures preserved the first-pass row sequence from
the regular captures. Geometric Shadows at 44.1 kHz exposed a limit of
threshold alignment. The first GF1 start write landed 20 output frames
apart after aligning the PCM onsets of the two captures. Aligning the
captures on that write raised their whole-pass correlation from 0.210
to 0.972. With the same correction, BeatGlow's correlation with the
per-frame capture rose from 0.451 to 0.658. The earlier tables retain the
regular captures and their original onset alignment.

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
- The modulation fixture captures GF1 pitch and volume registers as effects
  resume. Vibrato retains its phase when a note interrupts it, including
  a note that sets a portamento target. An empty row ending vibrato restores
  the unmodulated pitch and resets the phase. Tremolo uses the GF1 driver's
  signed modulation table, keeps its phase across a retrigger during the
  effect, and holds the last volume when the command ends. In Frere Jacques,
  the original's 5xy volume slide stops on the tick that reaches the pitch
  target. The subsequent 6xy applies a volume slide again.
- Two portamento fixtures verify that 3xx and 5xy preserve an established
  target across ordinary notes. A different instrument with a portamento
  note restarts an already pitched voice at its current frequency. An
  instrument-only portamento row leaves the active voice playing. The
  register audit paired all 3,006 gain writes and 5,292 frequency writes
  across both fixtures and both rates without a value mismatch.
- Renaissance initializes each channel's portamento speed to one
  1/256-period unit. A nonzero 3xx replaces it with the number of whole
  periods in the command. The low-pitch fixture exercises 5xy before
  any 3xx while two other channels continue downward slides. In Geometric
  Shadows, using the initial speed cleared eight frequency-step differences
  at each rate. The corrected replay matched all 242 internal pitch values
  paired across both rates in the affected passage.
- In the pitch-effect fixture, both GF1 timers expire together 253.44 ms after the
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

### Timing through the sustained portions

A diagnostic rendered each of the ten ranked songs twice at both rates.
Both versions started from the first GF1 voice write. The second applied
the original editor's measured delay to each matched note start before
generating the chip frames. The mix code was identical between versions.

| Chip frames compared | Simultaneous starts | Rounded note delays | Exact captured chip frames |
| --- | ---: | ---: | ---: |
| Whole first pass | 0.546-0.936 | 0.901-0.978 | 0.976-0.994 |
| First 2 ms after any note start | 0.474-0.951 | 0.526-0.982 | 0.942-0.990 |
| 2 to 20 ms after any note start | 0.523-0.922 | 0.891-0.976 | 0.968-0.995 |
| More than 20 ms after any note start | 0.549-0.943 | 0.903-0.979 | 0.976-0.994 |

These ranges are stereo correlations across twenty comparisons. A note
start mapped to the first chip frame affected by its register write.
Using the captured chip-frame index improved all twenty comparisons
in every window over rounding the relative delays. The differences
continue into the sustained waveform because each note retains its
initial phase offset. The diagnostic takes its timing from the reference
songs. BeatGlow's normal Renaissance profile still schedules simultaneous
tracker events at one frame.

## Independent GUS emulator cross-check

The timing and pitch-sweep fixtures also ran in 86Box v6.0 (build 9001)
with FreeDOS, a 33.333 MHz Intel 486DX on an ALi M1429 board, and a 1 MB
GUS Classic at 240h, IRQ 7 and DMA 3. The editor, configuration and
modules match the Staging run. Both editors loaded the modules through
the file picker. Loading the pitch sweep from the DOS command line
played only four channels in the initial 86Box test.

The 86Box probe logged writes to GF1 voice control register 0 at
stopped-to-playing transitions. Each record includes the emulated clock,
channel, sample address and frequency register. It also logged timer
overflows and tapped the stereo integer mix at the end of
GUS voice polling, before board filtering or the host mixer. The 86Box
model uses 19,293 Hz for 32 voices. The Staging capture uses the nominal
19,293.75 Hz. [86Box v6.0 GUS source](https://github.com/86Box/86Box/blob/v6.0/src/sound/snd_gus.c)

- Pitch Sweep matched all 1,008 first-pass note starts by channel,
  sample address and frequency. Median time between consecutive voice
  starts on a row was 65.49 microseconds in 86Box and 73.17 in the pinned
  Staging setup.
- Both runs produced a 20.08 ms effect timer interval in steady state.
  The row timer used 7.68, 3.84 and 6.40 ms as the fixture changed tempo.
  The six note starts matched addresses and frequency values. Relative to
  the first note, the next two starts agreed within 1 microsecond. The
  fourth started 3.84 ms earlier in 86Box, and the fifth and sixth started
  about 1.28 ms earlier. Each note followed the same numbered timer 2
  overflow in both traces. The first new interval was overflow 258 in
  86Box and overflow 259 in Staging, counting from the overflow that
  triggered the opening note. 86Box writes the live counter when the
  editor changes the timer register. Staging keeps the deadline it
  already scheduled and uses the new value when scheduling the next
  deadline.
- The first 7,000 chip frames of the opening note correlated at 0.99996
  after aligning on the register write and allowing for the two chip
  rates. With one offset for the first 5.39 seconds, correlation fell to
  0.752. Aligning separately at each of the six logged note starts gave
  correlations from 0.991 to 1.000 in short windows. This locates most of
  the difference in this fixture at the note transitions. The taps report
  mix levels on different scales.

These measurements apply to the two emulated machines. To resolve the
timing discrepancy, run the same editor, configuration and fixtures on a
DOS PC with a GF1-based GUS Classic. Capture the ISA register writes and
IRQ timestamps for the tempo changes. For digital mixer parity, sample the
GF1-to-DAC signal before the board's analog stage. Record stereo line-out
separately for comparison with the complete card output.

## Demos

The ranked WAV excerpt plays 24 seconds of FALL1.MTM starting 16 seconds
into the Go render. Frere Jacques plays 13 seconds. The two timing previews
play the same input through the Renaissance and OpenMPT profiles. The
track-reuse preview plays the offset tones and note cut. The verifier checks
both rates and read sizes, checks for clipping, and measures pitches, stereo
sample agreement and silence at the specified points.
