# SoundFont 2 test fixtures

SoundFont 2.04 banks written byte by byte for the SoundFont decoder tests.
They contain no third-party audio: every sample is generated from a sine,
a sawtooth or a seeded noise source. Each file is a regular Git file. The
sample end and loop end points are exclusive (the first point after the
sound or loop). Each sample is followed by 46 zero points.

- `tones.sf2`: 1442 bytes, 16-bit samples at 44100 Hz, bank 0 with four
  presets and two instruments. The "Sine" sample is one 100-point cycle of a
  sine, which is 441 Hz at its natural rate. It has root key 69 and a -4 cent
  pitch correction, so key 69 is within 0.1 cent of 440 Hz. It loops the
  whole sample. The "Saw" sample is one 168-point cycle of a sawtooth built
  from 20 harmonics (262.5 Hz natural), with root key 60, a -6 cent
  correction and a loop over the whole sample. Presets:
  - program 0 "Sine": full range, instrument "Sine" with attackVolEnv -7973
    (0.01 s), releaseVolEnv -2084 (0.3 s) and sampleModes 1 (loop).
  - program 1 "Saw": full range, instrument "Saw" with initialFilterFc 9521
    (2000 Hz in absolute cents), decayVolEnv 0 (1 s), sustainVolEnv 60 (6 dB)
    and sampleModes 1 (loop).
  - program 2 "Layered": the sine over the full range, plus the saw on
    velRange 100-127 only. Notes with velocity 0 to 99 play the sine alone.
  - program 3 "Split": the sine on keys 0-59 and the saw on keys 60-127. The
    saw zone has coarseTune +12, so key 60 sounds the saw an octave above its
    root (about 523 Hz).
- `drums.sf2`: 140126 bytes, 24-bit samples at 44100 Hz, bank 128 with one
  preset "Kit" (program 0) and one instrument with four key zones. The 24-bit
  values are split into the smpl chunk (upper 16 bits) and an sm24 chunk
  (lower 8 bits), so the file exercises the sm24 path. Zones:
  - key 36 "Kick": a 60 Hz sine with an exponential decay to -60 dB over 0.3
    s, with no loop. Its original pitch is 36, so key 36 plays it unshifted.
  - key 38 "Snare": 0.2 s of white noise from the xorshift32 generator with
    seed 0x5EED0001, decaying to -60 dB, with no loop.
  - key 42 "ClosedHat": 0.05 s of xorshift32 noise (seed 0x5EED0002) through
    a one-pole high-pass (a = 0.9), with exclusiveClass 1.
  - key 46 "OpenHat": 0.5 s of the same high-passed noise (seed 0x5EED0003),
    with exclusiveClass 1. Keys 42 and 46 share the class, so each one cuts
    the other when it starts.

## Expected sound

With `tones.sf2`, program 0 is a steady sine at about 440 Hz with a 10 ms
attack and a 0.3 s release. Program 1 starts at full level and decays over one
second to 6 dB below the peak, with the saw's upper harmonics filtered at
2000 Hz. Program 2 sounds the sine for every velocity and adds the saw from
velocity 100. Program 3 sounds the sine below key 60 and the saw an octave
above its root from key 60 up.

With `drums.sf2`, key 36 is a short low thump, key 38 a noise snare, key 42 a
short tick, and key 46 a longer hiss that the closed hat cuts off.
