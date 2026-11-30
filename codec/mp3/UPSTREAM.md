# MP3 stream profile

BeatGlow decodes MPEG-1, MPEG-2, and MPEG-2.5 Layer III without cgo. It
accepts mono and stereo at the native sample rate and keeps the PCM format
fixed for the stream. Free-format detection requires three compatible
headers at a consistent frame spacing.

The stream reader preserves leading ID3v2 metadata and artwork. It reads
Xing, Info, and VBRI frame counts and trims encoder delay and end padding
when present in the Xing or Info extension. Decoding uses a bounded
compressed input buffer on both files and forward-only streams.

The encoder writes MPEG-1 Layer III CBR from normalized PCM at 44.1 or
48 kHz. It uses long blocks and writes an Info frame with the delay, padding,
and frame count. The analysis and synthesis filters follow ISO/IEC 11172-3.
FFmpeg and mpg123 serve as independent reference decoders.

## Stream recovery

After a valid leading ID3v2 tag, probing and decoding may skip a bounded
prefix while looking for consecutive, compatible Layer III frame headers.
The bytes before the first accepted frame occupy no audio time.

Once audio framing is established, decoding returns the valid PCM prefix
and then reports a corrupt frame or missing bit-reservoir dependency with
`mp3.ErrCorruptStream`. Known metadata and padding can appear between
frames. Silently omitting damaged frames would shorten the timeline and
make gapless sample counts unreliable.

## ISO fixtures and benchmarks

Fetch the seven benchmark bitstreams and reference WAVs from the
[ISO audio conformance archive](https://standards.iso.org/iso-iec/14496/-26/ed-2/en/).
The script requests just the selected entries from the reference WAV ZIP.
The Go tests verify SHA-256 for every fixture they open.

```sh
python3 scripts/mp3-iso-fixtures.py "$MP3_FIXTURES_DIR"
BEATGLOW_MP3_ISO_DIR="$MP3_FIXTURES_DIR" go test ./codec/mp3 -run '^TestMP3ISOReference$'
GOMAXPROCS=1 BEATGLOW_MP3_ISO_DIR="$MP3_FIXTURES_DIR" \
  go test ./codec/mp3 -run '^$' -bench '^BenchmarkMP3ISO' -benchmem -benchtime=120ms -count=10
```

The benchmark set covers MPEG-1 mono and stereo, mixed windows, and
MPEG-2 and MPEG-2.5 intensity stereo. Encoding benchmarks use the
44.1 kHz stereo and 48 kHz mono reference WAVs at 192 kb/s. Each result
reports audio seconds processed per elapsed second. Compare same-host
before and after runs with `benchstat`.

## Hot paths

On ARM64 (NEON) and AMD64 (SSE2), the synthesis DCT and encoder analysis
evaluate eight rows per input load. The synthesis window keeps running
sums in registers and accumulates the history in the original order.
`purego` builds and other architectures use scalar transforms.

The encoder reuses each spectral line's fractional power across gains
and stops evaluating a gain once its distortion reaches the best valid
candidate. Huffman planning checks only the cheapest applicable book in
each escape family. The decoder uses an eight-bit Huffman prefix lookup
with tree traversal for longer codes and near the end of the bit range.
The encoder and decoder index MDCT rows in place to avoid copying them.

The first optimization pass used ten alternating baseline and candidate
runs with Go 1.27.3 and `GOMAXPROCS=1`. The table shows the measured
reductions in time per operation.
Decode and waveform each used four ISO streams. Encode used two clips.

| Host | Stream decode | Waveform | CBR encode |
| --- | ---: | ---: | ---: |
| Apple M2 (ARM64) | 9% to 24% | 16% to 26% | 15% to 16% |
| Intel N100 (AMD64) | 25% to 43% | 22% to 35% | 73% to 74% |

The optimized decoder matched the baseline PCM sample-for-sample on
37 complete ISO streams. The other three bitstreams returned the same
errors as the baseline. The two encoder clips also produced identical
bitstreams at 128, 192, and 320 kb/s.

The second pass compared against `e130df7` with the same toolchain and
parallelism. Ten alternating runs per case used `-benchtime=120ms`.
Decode and waveform used cases `l3_10102`, `l3_10202`, `l3_20245`, and
`l3_25208`. Encode used the two reference WAVs named above.

| Host | Stream decode | Waveform | CBR encode |
| --- | ---: | ---: | ---: |
| Apple M2 (ARM64) | 33.5% to 45.8% | 29.7% to 40.7% | 71.7% to 73.7% |
| Intel N100 (AMD64) | 24.8% to 32.4% | 18.3% to 24.1% | 73.6% to 75.0% |

Decoded PCM hashes, sample counts, and stream errors matched the
baseline for all 40 Layer III bitstreams. The two reference WAVs
produced byte-identical MP3s at 32, 96, 128, 192, and 320 kb/s.
The exact comparisons passed on native ARM64 and AMD64, including
`GOAMD64=v3`. On ARM64 they also passed with `purego`.

## Former decoder

The former decoder in `internal/mp3` came from go-mp3 v0.4.0 at
`ee5b0e67ede1524dde9e39c1b65c13df858e61d3`. It carries the upstream MIT
license. Go-mp3's decoder is a port of minimp3 at
`ea99364f61c14656440e8d77e9c233ccf3124633`, released under CC0-1.0.
[Go-mp3 source and provenance](https://github.com/tphakala/go-mp3/tree/ee5b0e67ede1524dde9e39c1b65c13df858e61d3),
[Minimp3 source and dedication](https://github.com/lieff/minimp3/tree/ea99364f61c14656440e8d77e9c233ccf3124633), and
[MIT license](LICENSE.md).
