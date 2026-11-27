# TrueHD parser and PCM reconstruction

The Go parser and decoder adapt the Apache-2.0 `truehd` crate from
[truehdd/truehdd at 1f626f03c565b2fe71dab4a683c6fea61165cd03](https://github.com/truehdd/truehdd/tree/1f626f03c565b2fe71dab4a683c6fea61165cd03/truehd),
retrieved November 27, 2026. [LICENSE.md](LICENSE.md) contains the root license that
`truehd/LICENSE` points to in the upstream tree and preserves the upstream
`truehd/NOTICE` attribution.

The port validates FBA access-unit boundaries, major sync, presentation
masks, substream directories, CRCs, and restart headers. It reconstructs
24-bit PCM for native mono, stereo, 2.1, 3.0, 3.1, 4.0, 4.1, 5.0 (side),
5.1 (side), and 7.1 channel presentations using restart syntax A or B.
The Go code combines residual, predictor, and matrix state in fixed-size
storage and handles padding described by the substream terminator.
The decoder accepts the integer prediction coefficients produced by FFmpeg.

The port uses these source modules:

- Framing and presentations: `process/{extract,mod}.rs` and
  `structs/{access_unit,sync,substream,restart_header}.rs`
- PCM: `process/decode.rs`, `structs/{block,channel,filter,matrix}.rs`, and
  `utils/dither.rs`
- Huffman and checksums: `utils/{bitstream_io,crc}.rs`

Supported PCM streams use a fixed rate and channel layout and carry restart
headers at major syncs. TrueHD Atmos streams can carry an extra object
substream using restart syntax C. The parser verifies its boundaries and
restart CRC, plus the segment checksums when declared. The decoder
reconstructs the highest channel-based presentation. Object rendering and
block-level error protection in decoded substreams are outside this scope.

## Test fixtures

The stereo and 5.1 fixtures contain synthesized tones encoded by
FFmpeg 9.0.2. The 5.1 file has distinct tones in FL, FR, FC, LFE, SL, SR
order. The stereo file ends in an access unit containing extra padding.
The following commands reproduce those fixtures from this directory.

```sh
tones='0.375*sin(2*PI*400*t)*between(t\,0.00\,0.01)'
tones="$tones"'|0.375*sin(2*PI*500*t)*between(t\,0.01\,0.02)'
tones="$tones"'|0.375*sin(2*PI*600*t)*between(t\,0.02\,0.03)'
tones="$tones"'|0.375*sin(2*PI*60*t)*between(t\,0.03\,0.04)'
tones="$tones"'|0.375*sin(2*PI*700*t)*between(t\,0.04\,0.05)'
tones="$tones"'|0.375*sin(2*PI*800*t)*between(t\,0.05\,0.06)'
ffmpeg -v error -f lavfi -i "aevalsrc=${tones}:s=48000:d=0.06:c=5.1(side)" \
  -c:a pcm_s24le surround.wav
ffmpeg -v error -f lavfi \
  -i 'aevalsrc=0.375*sin(2*PI*400*t)|0.125*sin(2*PI*500*t):s=96000:d=0.021:c=stereo' \
  -c:a pcm_s16le stereo.wav
ffmpeg -v error -i surround.wav -c:a truehd -strict experimental -f truehd \
  testdata/48000-51.thd
ffmpeg -v error -i stereo.wav -c:a truehd -strict experimental -f truehd \
  testdata/96000-stereo.thd
ffmpeg -v error -i surround.wav -c:a truehd -strict experimental -f matroska \
  ../../testdata/matroska-truehd-51.mka
```

The decode test compares the SHA256 of the interleaved 24-bit output with
the original WAV converted to signed little-endian 24-bit PCM. The 5.1
case presents 2,880 frames and the stereo case presents 2,016. FFmpeg also
decoded both bitstreams to the same PCM bytes.

The following commands generate the six additional FFmpeg layouts with
one active speaker per 8 ms section. Each format is verified against
the original PCM and an independent FFmpeg decode.

```sh
make_fixture() {
  name=$1
  layout=$2
  shift 2
  tones=
  frame_ms=0
  for frequency do
    start=$(printf '0.%03d' "$frame_ms")
    frame_ms=$((frame_ms + 8))
    end=$(printf '0.%03d' "$frame_ms")
    tone="0.375*sin(2*PI*$frequency*t)*between(t\\,$start\\,$end)"
    tones="${tones:+$tones|}$tone"
  done
  ffmpeg -v error -f lavfi -i "aevalsrc=${tones}:s=48000:d=$end:c=$layout" \
    -c:a pcm_s24le "$name.wav"
  ffmpeg -v error -i "$name.wav" -c:a truehd -strict experimental -f truehd \
    "testdata/48000-$name.thd"
}
make_fixture 2.1 2.1 400 500 60
make_fixture 3.0 3.0 400 500 600
make_fixture 3.1 3.1 400 500 600 60
make_fixture 4.0 4.0 400 500 600 700
make_fixture 4.1 4.1 400 500 600 60 700
make_fixture 5.0-side '5.0\(side\)' 400 500 600 700 800
```

The 7.1 fixture comes from
[`testdata/generate_71.py`](testdata/generate_71.py). The fixture generator
synthesizes distinct source tones in FL, FR, FC, LFE, SL, SR, BL, BR order
and writes three FBA substreams. The highest substream uses restart syntax B
and stores the back-left tone with the inverse matrix's dither subtracted.
The dither table comes from the pinned Apache-2.0 source. The expected PCM
comes directly from the generated tones. The generator also writes a
WAVE-order reference for independent comparison with FFmpeg.

```sh
python3 testdata/generate_71.py "$fixture_dir"
ffmpeg -v error -f truehd -i "$fixture_dir/48000-71.thd" \
  -c:a pcm_s24le -f s24le "$fixture_dir/ffmpeg-71.pcm"
cmp "$fixture_dir/48000-71-wave.pcm" "$fixture_dir/ffmpeg-71.pcm"
cmp testdata/48000-71.thd "$fixture_dir/48000-71.thd"
cmp testdata/48000-71-objects.thd "$fixture_dir/48000-71-objects.thd"
```

The object-bearing fixture adds a fourth substream to the same 7.1 PCM
presentation. Its synthetic payload has syntax-C restart headers and
alternates between checksum-protected and unprotected segments. The decode
test compares its channel PCM to the same independent reference as 7.1.
