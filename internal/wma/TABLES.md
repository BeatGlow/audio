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

`tables.go` contains numeric parameters extracted from [FFmpeg n9.0 at d32b387f2b0a](https://github.com/FFmpeg/FFmpeg/tree/d32b387f2b0a484599d4587d651891f0c63c4238).
The source data carries its original copyright and
[LGPL-2.1-or-later terms](LICENSE.tables.txt). The three data sources are
`libavcodec/wmadata.h` (coefficient, gain, exponent band and line spectral
pair tables), `libavcodec/wma_freqs.c` (critical band edges), and
`libavcodec/aactab.c` (AAC scalefactor Huffman codes and widths).

Save those three files in a single input directory. Run the generator
from the repository root. It verifies the source checksums.

```sh
python3 scripts/generate-wma-tables.py "$input" > internal/wma/tables.go
goimports -w -local github.com/BeatGlow/audio internal/wma/tables.go
```

`pro_tables.go` contains the numeric Huffman books, band edges, and
decorrelation matrices from `libavcodec/wmaprodata.h` at the same FFmpeg
revision, under the same license.

```sh
python3 scripts/generate-wma-tables.py --pro "$input/wmaprodata.h" > internal/wma/pro_tables.go
goimports -w -local github.com/BeatGlow/audio internal/wma/pro_tables.go
```

`voice_tables.go` contains numeric LSP, gain, pulse interpolation, and
denoise tables from `libavcodec/wmavoice_data.h` and the 94 window offsets
from `libavcodec/wmavoice.c` at the same revision.

```sh
grep -m 1 -A 8 'static const.*\[94\]' "$input/wmavoice.c" > "$input/voice-offsets.txt"
python3 scripts/generate-wma-tables.py --voice "$input/wmavoice_data.h" \
    "$input/voice-offsets.txt" > internal/wma/voice_tables.go
goimports -w -local github.com/BeatGlow/audio internal/wma/voice_tables.go
```

- [WMA Standard fixture sources](../../testdata/wma-standard.md)
- [WMA Pro, Lossless, and Voice fixture sources](../../testdata/wma-variants.md)
