# DSD decoding

The 96-tap DSD decimator in `bitstream_filter.go` uses a byte-lookup FIR with
fixed coefficients, table precision, and accumulation order.

BeatGlow packs the two halves of the FIR history into registers and reuses
its block buffers. For stereo, the PCM filter uses BeatGlow's existing SIMD
decimator where available. The container readers follow the
[Sony DSF specification](https://dsd-guide.com/sites/default/files/white-papers/DSFFileFormatSpec_E.pdf)
and [Philips DSDIFF 1.5 specification](https://www.sonicstudio.com/pdf/dsd/DSDIFF_1.5_Spec.pdf).

## Benchmarks

Median of eight runs on an Apple M2 with Go 1.27.3 and one scheduler thread.
Each operation opens and decodes a quarter-second stereo DSF held in memory.
The baseline is the initial Go implementation with a circular byte history and the
general planar PCM filter.

| Input and PCM output | Initial implementation | Optimized implementation | Allocations per operation |
| --- | ---: | ---: | ---: |
| DSD64 to 88.2 kHz | 3.57 ms | 1.36 ms | 109 to 89 |
| DSD1024 to 768 kHz | 81.11 ms | 26.97 ms | 822 to 449 |

## Compressed audio and SACD

The mono/stereo WavPack DSD block decoder in `internal/wavpack/dsd.go`
supports the WavPack mono, stereo, and multistream layouts through 32
channels without a native library. The SACD image and remote protocol readers
in `internal/dsd/sacd_image.go` and `internal/dsd/sacd_remote.go` are
clean-room implementations based on the sacd-spec project. DST decoding in
`internal/dsd/dst.go` follows that project's clean-room DST specification.
DoP packing follows the
[DoP open standard 1.1](https://dsd-guide.com/sites/default/files/white-papers/DoP_openStandard_1v1.pdf).
Remote SACD uses the published
[SACD Ripper protocol](https://github.com/aclater/sacd-spec/blob/main/spec/06-ps3-protocol.md).

`sacd-2064.iso.gz` is the synthetic
[`dst-stereo-5ch-2064.iso` test image](https://github.com/aclater/scarletbook-rs/tree/v0.6.1/corpus).
`stereo-dst.dff` contains its first two stereo DST frames with a DSDIFF
header. The tests compare both files with the upstream corpus's per-channel
hashes. `stereo-dsd.wv` uses two four-byte patterns repeated 1024 times and
was generated with WavPack's `-hh` mode. `wavpack-dsd-6ch.wv` is a synthetic
5.1 stream encoded by WavPack 5.9.0 from six deterministic DSD channels; its
test checks channel order and every decoded byte.
