# DTS Core reconstruction

The DTS Core reader uses [ETSI TS 102 114 V1.6.1 (2019-08)](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.06.01_60/ts_102114v010601p.pdf).
Tables 5-1 and 5-21 describe the headers, Table 5-28 describes the subframe
fields, and Table 5-29 describes the audio data arrays. The synthesis
filterbank follows section C.3.6. The floating output uses a gain of
`sqrt(2) / 65536` to match the reference PCM scale.

The decoder supports normal Core packets with up to five primary
channels and optional 64-fold LFE interpolation. It uses either reconstruction
filter, linear or Huffman allocation, linear or differential scale indices,
transient scale changes, Huffman-coded quanta, block-coded quanta and signed
scalar quanta (NFE), high-frequency vector quantization and four-tap
ADPCM. The predictor retains the latest subband samples across frames when
HFLAG is set.
The decoder labels channels using the
primary audio modes in Table 5-4 and keeps separate synthesis history for
each channel across packets. It returns normalized Float32 PCM.
The optional timestamp and auxiliary data in Table 5-30 are bounded
by the packet size and skipped during PCM reconstruction.
Tables 6-17 through 6-20 describe the XCh extension, which adds one
center-surround channel to a 5.1 Core. The extension shares Core's
subframe group counts and synchronization cadence and has its own
channel coding and predictor history. Standalone PCM removes the
center-surround contribution from the side channels under section 6.1.
Joint subbands, other channel and frequency extensions, sum/difference
coding and 128-fold LFE interpolation remain unsupported.
Core-dependent XLL uses a separate signed 24-bit Core synthesis path.
Both paths share Core packet parsing. The integer path supports 64-fold LFE
interpolation and XLL at the Core sample rate. It preserves the embedded
center-surround fold for residual synthesis. The XLL matrix reverses the
fold after adding the residual.

The integer synthesizer uses Q23 cosine tables and separately rounds
the two Q21 filter contributions before overlap. The Q21 non-perfect
filter uses the 2019 D.8 taps. The fixed perfect filter uses the 2019 D.8
perfect-reconstruction column and four one-step tap corrections
established by synthetic impulse tests. The integer cosine and reciprocal
weight corrections were likewise established from synthetic inputs
compared with FFmpeg's bit-exact PCM. The 64-fold fixed LFE filter uses a Q23
impulse response measured with a saturated negative synthetic sample.
Its 512 little-endian signed int32 taps have SHA-256
`ab12a0b2df2b222c9a229f0e25f700d5bea67c40529547aca72dabe816465b22`.

The scale-factor Huffman rows SA129 through SE129 and the six-bit RMS table
come from ETSI V1.3.1 sections D.5.12 and D.1.1.
The numerical arrays in core_tables.go were transcribed from the published
rows of the ETSI document. The document SHA-256 is
`29f9e50575e48bfe55222c5f004088af379bc9a6c65274ed975a81dca10647ba`.
The Q22 lossy quantization steps use section D.2.1. The 125 valid
seven-bit scale values from section D.1.2, packed as little-endian uint32,
have SHA-256
`1c0c8b8d4e7adffbebd79354747e8937db6ecb8e6b2df141724eb2d284b88e4b`.
The 512 non-perfect FIR taps from section D.8, packed as little-endian
binary64, have SHA-256 `55be899abd44800adde521095808e861a2f1b1aa95a73b27b0b8213a1cbd92b1`.
The perfect-reconstruction path uses the 512 taps in
[ETSI V1.2.1, section D.8.1](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.02.01_60/ts_102114v010201p.pdf),
which match the independent Core PCM reference. The 2019 edition prints
different perfect-reconstruction coefficients. The 2002 taps packed
as little-endian binary64 have SHA-256
`252284f8b1b101f5c92a617ef3bfde2716cde9bbd7a9a9f7d2b728f250fa4cff`.
The 512 FIR taps for 64-fold LFE interpolation from section D.8, packed as
little-endian binary64, have
SHA-256 `9331e9897d84f2dce4a7f46b36af954e86644784ea558f01f5ba272ae3843513`.
Annex C.3.7 defines the phase and history lookup. The signed LFE samples
and scale index come from Table 5-29. The LFE gain combines the table's
`0.035` quantizer step and the conversion from signed 24-bit units to
normalized Float32 PCM.
Annex D.10 describes the dimensions and scaling of the two vector codebooks.
The bundled numerical values were extracted from a published transcription
of those tables and checked against a [second published copy](https://github.com/harletty/harletty-bridge/blob/69a31ac010d18bb6a9dbdb1095f2f85e1e95ff9d/dca/src/dcadec/tables.rs).
The files store vectors in
bitstream index order. The SHA-256 of the 4,096-by-4 little-endian Q13
ADPCM table is
`af49bd47e92dfb1abd153c27c2bfe275c2211d86efe58163962c0219ae033a74`.
The SHA-256 of the 1,024-by-32 signed Q4 high-frequency VQ table is
`f3d250515534f941e263a78437de0cda183da5f5262fc058a913ab11c93d45a0`.
Subband samples are limited to signed 24 bits after dequantization and
after ADPCM prediction in both the floating and integer paths. A loud
44.1 kHz stereo stream (frames 603 and 718, subband 0 of the right
channel) reaches about 8.7 million, beyond 2^23, and FFmpeg's `dca`
decoder saturates there too. Without the clip the output differed from
FFmpeg's by about -42 dB for those frames. Remaining differences against
FFmpeg's float output are below 2e-7 on near-silent blocks (FFmpeg's
24-bit integer subband precision) and clipped peaks when the PCM is
converted to integer samples.
FFmpeg is an external fixture generator and validation tool.

The `core-51.dts` fixture exercises both codebooks across
six packets. Its reference is FFmpeg's interleaved Float32 PCM. The
waveform fixture remuxes those packets into Matroska without re-encoding.

The `xll-xch-61.dts` fixture derives from the `STRMDATA` chunk of
`xll_xch_61_24_48_768.dtshd` in the
[pinned dcadec-samples corpus](https://github.com/foo86/dcadec-samples/tree/8665d5718888f2b9192516f86014cc3642ed653a).
The source file SHA-256 is
`ab29359bd0fbb958ce730496243aa082f4e8cdbd4cf058fe59867db130d755ad`.
The fixture clears the three-bit XCh joint index at bit offset 59
in each packet, removes its joint side information, and pads each
packet back to its declared length. The removed half-open bit ranges
relative to the XCh sync word are `[328,347)`, `[328,367)`,
`[376,418)`, `[443,460)`, `[437,454)` and `[449,466)` in packet
order. The XLL payloads are unchanged.
The fixture SHA-256 is
`e2e2d9c9c1bc52080281d86d077dc80a84e5febe3d52ee1e8a2a8fb433e13a05`.
The test compares all 3,072 seven-channel samples with interleaved
signed 32-bit little-endian PCM from decoding that derived fixture
with FFmpeg 9.0.2.

## Synthetic reference

The mono and stereo fixtures and references contain six frames of 512 samples. The mono
fixture has a 300 Hz tone at 48 kHz and 1,536 kb/s. The stereo fixture
has distinct left and right tones at 440 Hz and 930 Hz, respectively,
at 24 kHz and 768 kb/s. The PCM references contain little-endian
binary32 samples in channel-interleaved order. FFmpeg 9.0.2 generated
these files with the following commands.

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.15*sin(2*PI*300*t):s=48000:c=mono' -frames:a 6 -c:a dca -strict -2 -b:a 1536000 -f dts core-mono-nfe.dts
ffmpeg -i core-mono-nfe.dts -c:a pcm_f32le -f f32le core-mono-nfe.f32le
ffmpeg -f lavfi -i 'aevalsrc=0.15*sin(2*PI*440*t)|0.15*sin(2*PI*930*t):s=24000:c=stereo' -frames:a 6 -c:a dca -strict -2 -b:a 768000 -f dts core-stereo-nfe.dts
ffmpeg -i core-stereo-nfe.dts -c:a pcm_f32le -f f32le core-stereo-nfe.f32le
```

The perfect-reconstruction fixture sets FILTS on the six mono packets
and decodes the resulting stream with the same FFmpeg command.

The 5.1 fixture contains the first three 512-sample frames of a 24 kHz,
1,536 kb/s encode. Its channel frequencies in PCM order are 300, 500,
700, 90, 1,100 and 1,300 Hz. Every primary band uses scalar quantization,
and the LFE channel uses 64-fold interpolation.

```sh
ffmpeg -f lavfi -i 'aevalsrc=0.15*sin(2*PI*300*t)|0.15*sin(2*PI*500*t)|0.15*sin(2*PI*700*t)|0.15*sin(2*PI*90*t)|0.15*sin(2*PI*1100*t)|0.15*sin(2*PI*1300*t):s=24000:c=5.1(side)' -frames:a 3 -c:a dca -strict -2 -b:a 1536000 -f dts surround.dts
dd if=surround.dts of=core-surround-nfe.dts bs=4096 count=3
ffmpeg -i core-surround-nfe.dts -c:a pcm_f32le -f f32le core-surround-nfe.f32le
```

The waveform fixture remuxes the 5.1 DTS Core stream without re-encoding.

```sh
ffmpeg -nostdin -v error -fflags +bitexact -f dts \
  -i internal/dts/testdata/core-surround-nfe.dts \
  -c:a copy -fflags +bitexact testdata/matroska-dts-core-51.mka
```

The scale-book fixture takes the six mono packets and rewrites their scale
selector and side information under ETSI Table 5-24, one packet per
selector 0 through 5. The fixture uses the six-bit scale index corresponding
to each original seven-bit index rounded down to the nearest even index. Its
standalone FFmpeg PCM is saved as the reference.

The block-code fixture starts with the mono packet header and encodes
three 512-sample packets. Each packet allocates one of the seven block codes
to each of the first seven subbands, with scale indices 71 through 77.
The four sample digits in each code are
`(5*sample + 2*packet + group + 3*half + band) % levels`, using zero-based
indices. The PCM reference comes from FFmpeg using the same decode command
as the mono fixture.

The transient fixture encodes four 1,024-sample mono packets, one per
THUFF table from ETSI Annex D.5.2. Each packet assigns transient modes
0 through 3 to the first four subbands. The first scale index is
`71 + mode`, and each nonzero mode uses `79 + mode` after the change.
Each four-sample block code packs digits
`(sample + group + band + 2*half + packet) % 3`, with zero-based indices.
The PCM reference comes from the same FFmpeg decode command.

The auxiliary fixture adds a seven-byte auxiliary record to each packet
of the block-code fixture. The record uses the sync word from Table 5-31,
zero timestamp and downmix flags, and a CRC. The second packet also sets
the Table 5-30 timestamp to `0x13524680`. FFmpeg decodes the modified stream
to the same PCM bytes as the original.

The allocation fixture encodes five 512-sample mono packets, one per
BHUFF table from ETSI Annex D.5.6. Each band's allocation index is
`1 + band % 12` and its scale index is `80 + band % 7`. The first seven
allocations use block codes with digits
`(sample + group + band + half + packet) % levels`. The remaining
allocations use signed values `(sample + group + band + packet) % 9 - 4`.
Indices are zero-based. FFmpeg decodes the packets to the same PCM bytes
when the allocation indices are stored as fixed-width five-bit fields.

The sample codebooks come from ETSI Annex D.5. The 2019 edition omits
the last four D65 rows and prints the D129 entry for -37 with the wrong
sign. The missing rows and corrected sign come from [ETSI V1.2.1 (2002-12)](https://www.etsi.org/deliver/etsi_ts/102100_102199/102114/01.02.01_60/ts_102114v010201p.pdf).

The sample-codebook fixture encodes seven 512-sample mono packets.
For each allocation class, the selector is the packet index modulo the
number of Huffman books in that class. Each subband uses allocation
`1 + band % 10`, scale index `82 + band % 7`, and adjustment index
`(packet + allocation - 1) % 4`. The sample index in the book's sorted
symbol list is `(19*sample + 11*group + 7*band + 29*packet) % levels`.
The PCM reference comes from the same FFmpeg decode command.
