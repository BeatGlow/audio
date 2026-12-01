# Monkey's Audio fixtures

The Base64 files contain APE streams. The decoder tests compare the
recovered little-endian PCM with known samples or SHA-256 digests.
The APE 3.99 fixtures were made with the Monkey's Audio 13.50 console.

| Fixture | Compression | PCM | Sample frames |
| --- | --- | --- | --- |
| fast8 | Fast (1000) | 8-bit stereo | 47 |
| normal16-seek | Normal (2000) | 16-bit stereo | 73728 silent, then 31 signal |
| high24 | High (3000) | 24-bit mono | 93 |
| extra-high24 | Extra high (4000) | 24-bit stereo | 143 |
| insane32 | Insane (5000) | 32-bit stereo | 1320 |

The five inputs above use 44100 Hz. To regenerate them, start with a
32-bit unsigned state of `0x5D024BA2`. For each channel sample in
interleaved order, update the state to `1664525 * state + 1013904223`
with 32-bit wraparound and write its high 8, 16, 24, or 32 bits to the
WAVE data chunk in little-endian order. For `normal16-seek`, write the
silent samples first without advancing the state. Pass `-c<level>`
to `mac input.wav output.ape`. Pass
`-t "Title=APE fixture|Artist=BeatGlow"` for `normal16-seek`.

`surround7-24` is extra-high 24-bit PCM with seven distinct channels
and WAVE speaker mask `0x70f`. `float-stereo` includes signed zero,
subnormals, infinities, and NaN payloads. `rail32` starts with 5000
samples at the positive 32-bit rail, then switches to the negative
rail for 100 samples. That transition exercises the wide residual escape.

`synthetic3930` through `synthetic3980` contain 37 samples of mono
16-bit PCM at 44100 Hz. Their sample at index `i` is
`((i * 73 XOR i * i * 11) mod 853) - 430`. The synthetic fixtures
exercise the legacy entropy model and both header layouts. Monkey's
Audio SDK 13.50 decoded them to the expected PCM.

The `archive` inputs contain synthetic PCM encoded with the original
Monkey's Audio tools, then decoded with SDK 13.50. The 2.10 fixtures
use the original sample sum in place of CRC32. The 2.10 and 3.80
Fast seek fixtures share 9212 zeros followed by
`1, 0, -1, 1, 31, -17, 0, 15, 0, -12, 1, 1, 5, 0, 0, 4`.
Their second compressed frames start at bits 25 and 14, respectively.
The 3.51 Fast fixture covers the unsigned 8-bit predictor. The 2.10
and 3.51 Normal and High fixtures contain the same 1024 mono 16-bit
samples. The 3.51, 3.80 and 3.92 Extra High fixtures contain 512 mono
16-bit samples and exercise three versions of the predictor. The 3.88
and 3.92 Normal fixtures encode the same stereo PCM with different
entropy coders. The 3.92 High fixture contains 19 stereo frames and
exercises the short-frame path.

The vendor SDK directly verified the synthetic marker cases. Marker
0000 is the earliest Fast predictor applied to 96 samples. The 2700
Extra High fixture tests three delay pairs with nonzero offsets. The
3600 and 3700 High and Extra High fixtures cover both intermediate
predictor families. The 3700 High fixture crosses a bit-aligned frame
boundary. The 3900 fixture exercises a wide range-coded remainder.
The 3821
flagged-silence fixture decodes to unsigned 8-bit zero. The 3891 fixture
uses two contiguous four-byte CRC words and decodes to 10000 silent
mono samples. The 3920 fixture omits the CRC flag and has no frame data,
which the vendor decodes as silence across two frames. Vendor seek
comparisons crossed the frame boundary in both silence fixtures.

The seek regression assembles two existing compressed frames across
a 4 GiB seek-table rollover in a sparse file. The vendor SDK verified
the expected seek result. Separate verification used a complete
7.1 GiB vendor-encoded APE file and compared seeks on both sides of
its rollover. The 3.94 normal and extra-high first-frame results and
the complete 3.97 result were also compared against the SDK using the
external [FFmpeg FATE corpus](https://fate-suite.ffmpeg.org/lossless-audio/)
and [Monkey's Audio sample archive](https://samples.ffmpeg.org/monkeyaudio/).
