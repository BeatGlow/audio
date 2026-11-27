# AAC-LC 5.1 decoder sources

AAC-LC decoding and DSP are adapted from
[WaxFlow at revision 61e9861812d21120e4b741d1e9f0d9ef026c5a08](https://github.com/colespringer/waxflow/tree/61e9861812d21120e4b741d1e9f0d9ef026c5a08/codec/aac).
Copyright 2026 Cole Springer. See [LICENSE.md](LICENSE.md) for the MIT terms.
The imported decoder sources are bits.go, decode.go (now decoder.go),
filterbank.go, huffman.go, ics.go, imdct.go, skip.go, stereo.go, tables.go,
and tns.go. BeatGlow keeps the AAC-LC decoding path for ISO channel
configuration 6, validates the complete frame and speaker-element sequence,
and writes PCM to its native channel planes.

The codewords, bit lengths, and scalefactor-band boundaries in tables_hcb.go
are transcribed from
[VisualOn aacenc/src/aac_rom.c at revision a277487e051e92e99a532294eed3c673f4d879f2](https://github.com/mstorsjo/vo-aacenc/blob/a277487e051e92e99a532294eed3c673f4d879f2/aacenc/src/aac_rom.c).
Copyright 2003–2010 VisualOn, Inc. See [LICENSE-VisualOn.md](LICENSE-VisualOn.md)
and [NOTICE-VisualOn.md](NOTICE-VisualOn.md) for the Apache-2.0 terms and notices.
The transcription flattens the C multidimensional arrays in row-major order,
unpacks the paired codeword lengths from the high and low bytes, and
expands the indexed long and short band-offset arrays. The 7,350 Hz rate
uses the 8,000 Hz tables under
[ISO/IEC 14496-3:1999/Cor.1:2001, Table 4.5.1](https://standards.iteh.ai/catalog/standards/sist/37a41f95-f9aa-4de3-8170-2dfb0401859a/iso-iec-14496-3-1999-cor-1-2001).
