# WMA 1 and 2 sources

The decoder follows the published [WMA v1/v2 bitstream notes](https://github.com/ColeSpringer/WaxFlow/blob/689f5a78b526cf996a783dae16ff93848e9cf969/docs/notes/wma-bitstream.md).
Container parsing follows Microsoft's [ASF Specification, revision 01.20.05](https://download.microsoft.com/download/7/9/0/790fecaa-f64a-4a5e-a430-0bccdab3f1b4/ASF_Specification.doc),
sections 3 to 5 and 9 to 11.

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

[WMA fixture sources and reference PCM](../../testdata/wma-standard.md)
