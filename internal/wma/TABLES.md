# WMA bitstream sources

The WMA Standard decoder follows the published [WMA v1/v2 bitstream notes](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/docs/notes/wma-bitstream.md).
The other decoders follow the published
[WMA Pro notes](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/docs/notes/wma-pro-bitstream.md),
[WMA Lossless notes](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/docs/notes/wma-lossless-bitstream.md),
and [WMA Voice notes](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/docs/notes/wma-voice-bitstream.md).
Container parsing follows Microsoft's [ASF Specification, revision 01.20.05](https://download.microsoft.com/download/7/9/0/790fecaa-f64a-4a5e-a430-0bccdab3f1b4/ASF_Specification.doc),
sections 3 to 5 and 9 to 11.

Microsoft's [Bitstream Syntax for Multi-Process Audio Decoding publication](https://patents.google.com/patent/US7885819B2/en)
describes separate baseband, spectrum, frequency extension, and channel
extension layers in WMA Pro. The [native decoder measurements](../../testdata/wma-variants.md#wma-pro-supplemental-tile-payloads)
verify base-layer playback with supplemental payloads present. The exact
syntax and reconstruction of the active low-bit-rate layers remain open.

Lossless accepts seeded CDLMS taps where
the published signed and zero-extended interpretations agree after
storage in a signed 16-bit tap. Ambiguous negative taps remain unsupported.

`tables.go`, `pro_tables.go` and `voice_tables.go` hold the numeric tables
the bitstreams define: coefficient, gain, exponent band, line spectral pair
and critical band tables, the Huffman books, band edges and decorrelation
matrices of WMA Pro, and the LSP, gain, pulse interpolation, denoise and
window offset tables of WMA Voice.

- [WMA Standard fixture sources](../../testdata/wma-standard.md)
- [WMA Pro, Lossless, and Voice fixture sources](../../testdata/wma-variants.md)
