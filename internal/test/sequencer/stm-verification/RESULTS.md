# STM replay results

All ten ranked tracks and five fixtures matched the pinned native
first-pass duration, tick positions, and PCM sample for sample at 44.1
and 48 kHz. BeatGlow produced identical PCM and traces at read sizes of 113
and 1024 frames. The native runs use the 2.2, 2.24 and 2.3 drivers
identified in the [verification setup](README.md).

The 48 kHz comparisons below report normalized PCM error against OpenMPT
and the observed row alignment. The audit also logs the 44.1 kHz
comparison for each input. Differences are expected from the clock,
8-bit mono mixer and driver-specific effect handling.

| Input | Native frames | Native ticks | OpenMPT frames | OpenMPT RMS / peak / correlation | OpenMPT rows |
| --- | ---: | ---: | ---: | ---: | --- |
| The White Tiger | 8,699,394 | 8,886 | 8,521,674 | 0.184819 / 1.132843 / 0.010245 | 1792 matching rows, max drift 177660 frames |
| Fracture in space-PM | 21,214,497 | 21,669 | 20,781,091 | 0.140442 / 1.156921 / 0.034648 | 3480 matching rows, max drift 433226 frames |
| Georythmics-PM | 4,511,232 | 4,608 | 4,419,072 | 0.277690 / 1.331177 / 0.011426 | 768 matching rows, max drift 92040 frames |
| I have a dream | 8,552,544 | 8,736 | 8,377,824 | 0.183327 / 1.015625 / 0.001073 | 1456 matching rows, max drift 174600 frames |
| --B-a-b-A--2-- | 20,864,448 | 21,312 | 20,438,208 | 0.258650 / 1.454010 / 0.008861 | 7104 matching rows, max drift 426180 frames |
| Information -Raw mix | 6,285,312 | 5,632 | 6,138,880 | 0.181906 / 0.944244 / 0.265489 | 1408 matching rows, max drift 146328 frames |
| digital beat | 1,879,680 | 1,920 | 1,841,280 | 0.218767 / 1.037384 / 0.001081 | 320 matching rows, max drift 38280 frames |
| Kingdom Of Knowledge | 8,570,743 | 7,680 | 8,371,200 | 0.114144 / 0.618530 / 0.003323 | 1536 matching rows, max drift 199413 frames |
| Future Brain | 8,180,524 | 8,356 | 8,013,404 | 0.172941 / 0.922150 / 0.039381 | 1368 matching rows, max drift 167000 frames |
| Neanderthal fun | 7,894,656 | 8,064 | 7,733,376 | 0.265510 / 1.388916 / 0.010108 | 1344 matching rows, max drift 161160 frames |
| layout-200.stm | 74,979 | 75 | 73,425 | 0.039279 / 0.244171 / 0.472700 | 15 matching rows, max drift 1449 frames |
| tempo-210.stm | 45,478 | 46 | 44,542 | 0.109442 / 0.264954 / -0.023559 | 8 matching rows, max drift 816 frames |
| effects-220.stm | 76,362 | 78 | 74,802 | 0.072982 / 0.245148 / 0.215943 | 13 matching rows, max drift 1440 frames |
| arpeggio-224.stm | 35,244 | 36 | 34,524 | 0.092008 / 0.245758 / 0.051094 | 6 matching rows, max drift 600 frames |
| combined-23.stm | 74,880 | 78 | 74,802 | 0.077353 / 0.253448 / 0.012096 | 13 matching rows, max drift 72 frames |
