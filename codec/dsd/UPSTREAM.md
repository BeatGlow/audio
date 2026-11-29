# dsd2pcm fork

The 96-tap DSD decimator in `codec/dsd_filter.go` ports Sebastian Gesemann's
`dsd2pcm.c`, with the original FIR coefficients, table precision, and
accumulation order. The source is pinned at
[`6cfb3bad54c103a74f15f0399fa8f435ecc3592a`](https://github.com/clivem/dsd2pcm/blob/6cfb3bad54c103a74f15f0399fa8f435ecc3592a/dsd2pcm.c).
The [BSD-style license](LICENSE.md) includes the upstream copyright notices.

BeatGlow packs the two halves of the FIR history into registers and reuses
its block buffers. For stereo, the PCM filter uses BeatGlow's existing SIMD
decimator where available. The container readers follow the
[Sony DSF specification](https://dsd-guide.com/sites/default/files/white-papers/DSFFileFormatSpec_E.pdf)
and [Philips DSDIFF 1.5 specification](https://www.sonicstudio.com/pdf/dsd/DSDIFF_1.5_Spec.pdf).

## Benchmarks

Median of eight runs on an Apple M2 with Go 1.27.3 and one scheduler thread.
Each operation opens and decodes a quarter-second stereo DSF held in memory.
The baseline is the initial Go port with a circular byte history and the
general planar PCM filter.

| Input and PCM output | Initial port | Optimized port | Allocations per operation |
| --- | ---: | ---: | ---: |
| DSD64 to 88.2 kHz | 3.57 ms | 1.36 ms | 109 to 89 |
| DSD1024 to 768 kHz | 81.11 ms | 26.97 ms | 822 to 449 |
