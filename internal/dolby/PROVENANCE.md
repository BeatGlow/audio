# AC-3 and E-AC-3 decoder provenance

The Go decoding code in this directory was adapted from the `ac3/` package
in [MixMusic v0.5.10](https://github.com/fzn0x/mixmusic/tree/86aa8928a30297b31506a920b2baf6693556b9be/ac3).
BeatGlow uses the [upstream MIT license option](https://github.com/fzn0x/mixmusic/blob/86aa8928a30297b31506a920b2baf6693556b9be/docs/license.md)
and retains the complete license in [LICENSE.md](LICENSE.md).

The upstream package was implemented from ATSC A/52:2012 and ETSI TS 102 366
V1.4.1. Its tests compare with a standalone FFmpeg executable. The
imported Go files are ac3.go, aht.go, bitalloc.go, bits.go, block.go,
decoder.go, eac3.go, frame.go, mantissa.go, spx.go, tables.go, transform.go,
and vq.go. BeatGlow drops the desktop app integration, MP4 configuration API,
downmix API, and test hooks. The sample-rate and bitrate tables now in
frame.go come from the upstream config.go.

BeatGlow adds bounded syncframe parsing, fixed-format packet decoding, and
native speaker planes, including discrete back center for streams with a
single surround channel. The port shares BeatGlow's SIMD-accelerated CRC-16
and builds the immutable inverse-transform tables once per process. E-AC-3
decoding supports one program at 32, 44.1, or 48 kHz. A 5.1 independent
substream can be paired with one dependent substream to produce 7.1 PCM.
The dependent substream can add rear surrounds or additionally replace the
side surrounds. Syncframes in a program set must share rate and block count.
For Matroska `A_EAC3`, one block or lace payload carries the complete
set, with the raw independent and dependent syncframes concatenated in
stream order. Each syncframe declares its own size and CRC. A payload may
contain multiple complete sets. Each substream retains its own DSP state.
The decoder uses the dependent substream's line-mode dynamic range data
for the complete presentation.

The program and channel mapping follow ATSC A/52:2018 Annex E Table E2.5
and ETSI TS 102 366 V1.4.1 sections E.1.3.1 and E.2.8.
[ATSC A/52](https://www.atsc.org/wp-content/uploads/2021/04/A52-2018.pdf)
and [ETSI TS 102 366](https://www.etsi.org/deliver/etsi_ts/102300_102399/102366/01.04.01_60/ts_102366v010401p.pdf)

Additional programs, other dependent layouts, and enhanced coupling return
an unsupported error. JOC streams can supply their compatibility PCM
presentation. The decoder does not reconstruct JOC objects.
