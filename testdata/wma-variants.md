# WMA Pro, Lossless, and Voice fixtures

These files are synthetic PCM encoded with the Windows Media audio encoders.
The encoded files come from the WaxFlow corpus at revision
[`689f5a78b526`](https://github.com/ColeSpringer/WaxFlow/tree/689f5a78b526cf996a783dae16ff93848e9cf969).

| Local file | WaxFlow corpus file | What it exercises |
| --- | --- | --- |
| `wma-pro-51-long.wma` | `pro-44100-6ch-16-128k-long.wma` | A frame that exceeds its packet length and 5.1 decorrelation |
| `wma-pro-low-rate.wma` | `pro-32000-2ch-16-32k.wma` | Explicit rejection of the undocumented bandwidth extension |
| `wma-lossless-16-trim.wma` | `ll-44100-2ch-16-skip.wma` | 16-bit stereo and a partial final frame |
| `wma-lossless-24-51.wma` | `ll-48000-6ch-24.wma` | 24-bit 5.1 with a speaker mask |
| `wma-voice-8k.wma` | `voice-8000-4k.wma` | Both pitch interpolators, adaptive-window pulses, and comfort noise |
| `wma-voice-16k.wma` | `voice-16000-12k.wma` | 16-coefficient LSPs, large packet carry, and the final sample count |

Reference PCM was generated with FFmpeg 9.0.2. The test compares
interleaved float32 Pro PCM with a tolerance and uses exact SHA-256
digests for the Lossless PCM. FFmpeg left-justifies signed 32-bit PCM,
so the Lossless test shifts BeatGlow's right-justified samples before hashing.

The 16 kHz Voice fixture declares 63,727 samples. FFmpeg 9.0.2 emits
63,840 samples because a carry buffer bug affects superframes 49, 99, 109,
and 132. The comparison excludes those superframes and the short ranges
that inherit their decoder history. BeatGlow checks the declared length
and the remaining PCM. See the [published Voice oracle measurements](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/docs/notes/wma-voice-oracle-corpus.md#6-the-references-superframe-cache-defect).

```sh
ffmpeg -v fatal -i testdata/wma-pro-51-long.wma -f f32le - |
    gzip -n -9 > testdata/wma-pro-51-long.f32le.gz
ffmpeg -v fatal -i testdata/wma-lossless-16-trim.wma -f s32le - | shasum -a 256
ffmpeg -v fatal -i testdata/wma-lossless-24-51.wma -f s32le - | shasum -a 256
for rate in 8 16; do
    ffmpeg -cpuflags 0 -v fatal -i "testdata/wma-voice-${rate}k.wma" -f f32le - |
        gzip -n -9 > "testdata/wma-voice-${rate}k.f32le.gz"
done
```

## WMA Pro supplemental tile payloads

`wma-pro-base-with-payload.s16le.gz` is signed interleaved PCM from
Microsoft's WMA decoder in Windows Media Format Runtime 11, run as a
DirectX Media Object in Wine 11.0. The decoder received the original
`wma-pro-low-rate.wma` audio blocks in order, with only the 16-bit
enhancement selector in its `WAVEFORMATEX` extension cleared. The base
decoder returned 49,152 stereo frames at 32 kHz. BeatGlow compares every
sample within one signed 16-bit PCM step.

The archived Microsoft Update Catalog package has SHA-1
`0581874009280c186f856f079594d1ccc7a851f4`. Its `wmfdist11.exe` contains
the native `wmadmod.dll`. The reference uses the first enumerated output
type, signed 16-bit PCM, through `IMediaObject`.

Using the same encoded audio blocks, the native decoder produced these
SHA-256 values over raw PCM. All four cases returned 49,152 frames.

| Enhancement selector | Raw PCM SHA-256 |
| --- | --- |
| `0x0000`, `0x00c6`, `0x60c6` | `522fcf4bfb8dde70e63c9f997c48462b564e6611f5441e87cdc05c511d4e2670` |
| `0x20c6` (original fixture) | `7ebe40e9539efc8a5ef7fc83f406a942a586800bf2b803e497474815b3b2926e` |

These results verify the base-layer behavior for a cleared selector. They
also show that the original file requires its enhancement data to match
Microsoft's output.

In the original fixture, the first supplemental payload begins at bit 89
of the first 1,536-byte codec block, counting from zero. Its 87-bit prefix
appears again in a later tile. Clearing bit 89 of the first block had the
same PCM effect as clearing the entire first payload. Flipping any one of
the next four payload bits shortened the native output to 37,888 frames.
Those tests locate a control field in the payload, but its individual
subfields still need identification.

## WaxFlow fixture license

```text
MIT License

Copyright (c) 2026 Cole Springer

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
