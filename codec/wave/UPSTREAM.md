# WAVE reader provenance

The chunk parser and G.711 tables come from [go-wav v1.1.2](https://github.com/tphakala/go-wav/tree/beb60def69fe22f168e330df4d29d6cb3d855292).
The [MIT license](LICENSE.md) includes the upstream copyright and BeatGlow's attribution.

BeatGlow reads RIFF, RF64, and BW64 from an `io.Reader`. The reader bounds the
metadata scan and decodes data in fixed-size blocks. It unpacks samples directly
into reusable channel planes. WAVEFORMATEXTENSIBLE speaker masks stay attached
to the stream. The waveform mixer can consume IEEE floats before saturation.
