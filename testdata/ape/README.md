# Monkey's Audio fixtures

The Base64 files contain APE 3.99 streams made with the Monkey's Audio
13.50 console. The decoder tests compare the recovered little-endian PCM
with SHA-256 digests of the source WAVE data.

| Fixture | Compression | PCM | Sample frames |
| --- | --- | --- | --- |
| fast8 | Fast (1000) | 8-bit stereo | 47 |
| normal16-seek | Normal (2000) | 16-bit stereo | 73728 silent, then 31 signal |
| high24 | High (3000) | 24-bit mono | 93 |
| extra-high24 | Extra high (4000) | 24-bit stereo | 143 |
| insane32 | Insane (5000) | 32-bit stereo | 1320 |

All input files use 44100 Hz. To regenerate the signal, start with a
32-bit unsigned state of `0x5D024BA2`. For each channel sample in
interleaved order, update the state to `1664525 * state + 1013904223`
with 32-bit wraparound and write its high 8, 16, 24, or 32 bits to the
WAVE data chunk in little-endian order. For `normal16-seek`, write the
silent samples first without advancing the state. Pass `-c<level>`
to `mac input.wav output.ape`. Pass
`-t "Title=APE fixture|Artist=BeatGlow"` for `normal16-seek`.
