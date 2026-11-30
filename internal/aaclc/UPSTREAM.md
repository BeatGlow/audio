# AAC-LC implementation references

BeatGlow's AAC-LC codec follows [ISO/IEC 14496-3](https://www.iso.org/standard/76383.html),
subpart 4 for the raw data block, quantization, stereo tools, temporal
noise shaping, and filterbank. The codewords, scalefactor band boundaries,
and TNS bandwidth limits are the standard's numeric tables. ADTS framing
follows [ISO/IEC 13818-7](https://www.iso.org/standard/43345.html). The
progressive MP4 writer reuses the native ALAC sample table and media writer
and uses the `mp4a` sample entry and MPEG-4 elementary stream descriptor.

## Decoder validation

The decoder matched the signed 24-bit PCM from the
[ISO/IEC 14496-26:2024 electronic annex](https://standards.iso.org/iso-iec/14496/-26/ed-2/en/)
within one signed 24-bit sample step on `al00_08`, `al00_48`, `al00_96`,
`al04_48`, and `al05_44`. The comparison drops the two leading
1024-sample access units to align with the ISO reference files.
The three sine sweeps met the K=16 RMS limit. The other vectors
exercise TNS, pulse data, mid/side, intensity stereo, and window
switching. The ISO files stay outside this repository.
