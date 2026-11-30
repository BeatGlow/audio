# HE-AAC decoder references

The AudioSpecificConfig, program configuration, and AAC-LC fill element
signalling follow ISO/IEC 14496-3, sections 1.6.2 and 4.4. The HE-AAC decoder
uses BeatGlow's AAC-LC decoder for the core audio. It handles explicit SBR and
PS configuration and the backward-compatible sync extensions. [ISO/IEC
14496-3](https://www.iso.org/standard/76383.html)

Spectral band replication follows sections 4.4.2, 4.5.2 and 4.6.18 of the
bandwidth extension amendment and its corrigendum. The decoder parses time and
frequency envelopes, applies the complex QMF banks and generates the high
bands with inverse filtering and envelope adjustment. It supports the dual
rate and downsampled output paths. [Bandwidth extension](https://www.iso.org/standard/38148.html)
[Technical corrigendum](https://www.iso.org/standard/40623.html)

The SBR window, Huffman codewords, and 512 complex noise values are standard
tables transcribed from Ittiam libxaac. Its source files were
`encoder/ixheaace_sbr_rom.c` and `common/ixheaac_esbr_rom.c`. See the table
[license](LICENSE.md) and [notice](NOTICE.md).
[Ittiam libxaac revision](https://github.com/ittiam-systems/libxaac/tree/2fbadd57bca46693b7a077bcf1513131106d960c)

The parametric stereo implementation follows ISO/IEC 14496-3, Subpart 8,
sections 8.4 and 8.6 and Annex 8.B. Its tables come directly from the
specification. The hybrid filters, phase and level parameters, and stereo
mixing support the 20- and 34-band configurations. [Parametric coding for
high-quality audio](https://www.iso.org/standard/39382.html)

The decoder handles 1024-sample AAC-LC core access units and supported AAC
channel configurations. Parametric stereo uses a one-channel core. The AAC-LC
core also accepts tagged mono and stereo program configurations. The decoder
validates a 10-bit SBR extension checksum when present.

The Matroska and MP4 adapters preserve the decoded sample rate, channel order,
and presentation trimming. See the [Matroska and ISO
fixtures](../../testdata/matroska-aac.md) and [MP4 fixtures](../../testdata/mp4-heaac.md).
