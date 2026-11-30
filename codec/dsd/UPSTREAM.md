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

## Compressed audio and SACD

The mono/stereo WavPack DSD block decoder in `codec/dsd/wavpack.go` is a Go
port of [WavPack 5.9.0](https://github.com/dbry/WavPack/tree/5.9.0)'s DSD
unpacker and is distributed under its BSD-3-Clause license
([notice](LICENSE-WAVPACK.md)). Other WavPack channel layouts use the optional
WavPack library ABI. The SACD reader calls
[Scarletbook 0.6.1](https://github.com/aclater/scarletbook-rs/tree/v0.6.1)
for SACD parsing and frame decoding, available under the MIT or Apache-2.0
license. Compressed DSDIFF frames use the Go decoder in `codec/dsd/dst.go`,
written from the clean-room [DST specification](https://github.com/aclater/sacd-spec/blob/main/spec/05-dst.md)
(CC BY 4.0). Its public-domain conformance vectors are CC0 1.0. Scarletbook
remains an optional shared library for SACD parsing and audio streaming. DoP
packing follows the
[DoP open standard 1.1](https://dsd-guide.com/sites/default/files/white-papers/DoP_openStandard_1v1.pdf).
Remote SACD uses the published
[SACD Ripper protocol](https://github.com/aclater/sacd-spec/blob/main/spec/06-ps3-protocol.md).

`sacd-2064.iso.gz` is the CC0 synthetic
[`dst-stereo-5ch-2064.iso` test image](https://github.com/aclater/scarletbook-rs/tree/v0.6.1/corpus).
`stereo-dst.dff` contains its first two stereo DST frames with a DSDIFF
header. The tests compare both files with the upstream corpus's per-channel
hashes. `stereo-dsd.wv` uses two four-byte patterns repeated 1024 times and
was generated with WavPack's `-hh` mode.
