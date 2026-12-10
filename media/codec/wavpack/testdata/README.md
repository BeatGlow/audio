# WavPack PCM fixtures

Each entry in `pcm.json` contains 449 frames encoded with WavPack 5.9.0. The
`main` and `correction` fields hold base64-encoded WavPack files. The expected
SHA-256 values cover interleaved, little-endian 32-bit sample words. Integer
words are signed and right justified. Float words hold the original IEEE
bits, including signed zeros, subnormals, infinities, and NaN payloads.

The source is synthetic. The integer inputs combine silence, full-scale
samples, and varying channel signals. The float input combines the special
values with a signal whose level varies by powers of two. The lossless hashes
come from the input PCM. The lossy hashes come from `wvunpack -r -i`.

All streams were generated with `wavpack -m --blocksize=128 --raw-pcm` and
the rate, depth, and channel count given in the fixture. The extra flags are
`-f` for fast mode, `-hh` for native lossless mode, and
`-b3.5 -cc --use-dns` for hybrid mode. The `optimized32-native` stream also
uses `--optimize-int32` to exercise the WavPack 5 integer extension.
