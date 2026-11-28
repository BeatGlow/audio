# S3M replay results

All 128 combinations of input, hardware profile and rate passed.
Each reached first-pass EOF with the same frame count and tick positions
as st3play. Reads of 113 and 1024 frames produced identical floating-point
PCM and tick traces in BeatGlow. Every native PCM window met the fixed
limits documented in the [verification setup](README.md).

The table reports 48 kHz frame counts and the worst errors across both
rates. PCM error is normalized to full scale. OpenMPT row drift is the
largest aligned-row frame difference before either stream ended or
the row sequences diverged.

| Input | SB Pro frames | GUS frames | OpenMPT frames | SB Pro RMS / peak error | GUS RMS / peak error | OpenMPT drift, SB Pro / GUS frames |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| UnreaL ][ / PM | 19,429,082 | 19,431,934 | 19,430,996 | 0.000022 / 0.000061 | 0.000037 / 0.000314 | 1,903 / 987 |
| Catch that goblin!! | 5,493,318 | 5,494,961 | 5,493,871 | 0.000022 / 0.000061 | 0.000021 / 0.000061 | 553 / 1,502 |
| aryx | 6,779,624 | 6,790,624 | 6,789,888 | 0.000022 / 0.000061 | 0.000022 / 0.000061 | 10,260 / 2,724 |
| "Point of Departure" | 15,114,239 | 15,301,450 | 15,121,920 | 0.000022 / 0.000061 | 0.000022 / 0.000061 | 7,678 / 179,466 |
| Deep in her Eyes | 8,989,440 | 8,989,200 | 8,989,440 | 0.000022 / 0.000061 | 0.000024 / 0.000149 | 0 / 240 |
| Celestial Fantasia | 16,816,542 | 16,999,880 | 16,827,246 | 0.000021 / 0.000061 | 0.000022 / 0.000061 | 10,700 / 172,647 |
| "Click" - Necros/PM | 9,111,248 | 9,116,876 | 9,117,120 | 0.000022 / 0.000061 | 0.000022 / 0.000061 | 5,868 / 243 |
| Satellite one. | 5,160,960 | 5,160,822 | 5,160,960 | 0.000022 / 0.000061 | 0.000036 / 0.000291 | 0 / 138 |
| Aquaphobia  - 1993 / spring | 7,299,840 | 7,299,645 | 7,299,840 | 0.000022 / 0.000061 | 0.000022 / 0.000061 | 0 / 195 |
| UnreaL ][ - The 2ND Reality | 5,736,960 | 5,736,807 | 5,736,960 | 0.000022 / 0.000061 | 0.000027 / 0.000160 | 0 / 153 |
| AdlibZeroVolumeNote.s3m | 368,640 | 368,630 | 368,640 | 0.000011 / 0.000060 | 0.000011 / 0.000060 | 0 / 10 |
| FreqLimits.s3m | 368,640 | 368,630 | 368,640 | 0.000022 / 0.000060 | 0.000022 / 0.000060 | 0 / 10 |
| LoopReset.s3m | 422,400 | 422,388 | 422,400 | 0.000022 / 0.000060 | 0.000020 / 0.000060 | 0 / 12 |
| NOP.s3m | 368,402 | 368,630 | 368,640 | 0.000022 / 0.000060 | 0.000022 / 0.000061 | 234 / 10 |
| NoCombinedSlidesOnFirstTick-Fast.s3m | 119,947 | 122,879 | 120,000 | 0.000022 / 0.000053 | 0.000022 / 0.000060 | 50 / 2,699 |
| NoCombinedSlidesOnFirstTick-Normal.s3m | 119,947 | 122,879 | 120,000 | 0.000022 / 0.000053 | 0.000022 / 0.000059 | 50 / 2,699 |
| OffsetLoopWraparound.s3m | 287,371 | 287,992 | 288,000 | 0.000021 / 0.000060 | 0.000022 / 0.000060 | 619 / 17 |
| OffsetPastSampleEnd.s3m | 368,640 | 368,630 | 368,640 | 0.000022 / 0.000060 | 0.000016 / 0.000060 | 0 / 10 |
| OxxMemory.s3m | 837,818 | 837,809 | 837,504 | 0.000022 / 0.000054 | 0.000017 / 0.000061 | 309 / 301 |
| OxxMemoryWithRetrig.s3m | 719,685 | 737,275 | 720,000 | 0.000022 / 0.000061 | 0.000017 / 0.000061 | 310 / 17,005 |
| ParamMemory.s3m | 843,840 | 844,415 | 843,984 | 0.000022 / 0.000060 | 0.000022 / 0.000061 | 318 / 730 |
| PatternDelays.s3m | 144,000 | 143,996 | 317,760 | 0.000022 / 0.000060 | 0.000021 / 0.000061 | 173,760 / 173,764 |
| PatternDelaysRetrig.s3m | 40,320 | 40,318 | 51,840 | 0.000022 / 0.000060 | 0.000022 / 0.000060 | 0 / 1 |
| PeriodLimit.s3m | 1,319,773 | 933,086 | 1,320,156 | 0.000008 / 0.000060 | 0.000022 / 0.000061 | 377 / 380,412 |
| PeriodLimitUpper.s3m | 959,301 | 970,089 | 960,000 | 0.000022 / 0.000060 | 0.000022 / 0.000061 | 688 / 9,931 |
| PortaAfterArp.s3m | 368,640 | 368,630 | 368,640 | 0.000022 / 0.000060 | 0.000011 / 0.000061 | 0 / 10 |
| PortaSmpChange.s3m | 368,640 | 368,630 | 368,640 | 0.000021 / 0.000061 | 0.000020 / 0.000060 | 0 / 10 |
| RetrigAfterNoteCut.s3m | 368,640 | 368,630 | 368,640 | 0.000022 / 0.000058 | 0.000015 / 0.000060 | 0 / 10 |
| RetrigSlide.s3m | 81,600 | 81,597 | 81,600 | 0.000022 / 0.000061 | 0.000021 / 0.000060 | 0 / 3 |
| TonePortamentoWithAdlibNote.s3m | 1,919,162 | 1,966,068 | 1,920,000 | 0.000022 / 0.000061 | 0.000008 / 0.000061 | 825 / 45,348 |
| VibratoTypeChange.s3m | 208,800 | 208,796 | 208,800 | 0.000021 / 0.000060 | 0.000022 / 0.000060 | 84 / 80 |
| weirdloop.s3m | 21,809 | 15,157 | 152,712 | 0.000022 / 0.000059 | 0.000018 / 0.000058 | 0 / 0 |

The native reference adds triangular dither before converting to signed
16-bit PCM. The local replay uses floating-point output in this comparison.
OpenMPT renders an independent S3M interpretation with linear interpolation.
Its duration and PCM may differ when native DMA clocks, GUS voice allocation
and volume ramps, or legacy period overflow behavior are involved.
The audit prints the exact first row-flow difference where one occurs.
