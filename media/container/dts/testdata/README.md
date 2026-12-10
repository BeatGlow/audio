# DTS container fixtures

The container also reads the DTS streams in
`internal/dts/testdata`, which come from the dcadec-samples corpus (see the
README there). Their expected results are:

- The Core streams (`core-*.dts`) decode to the float references
  `core-*.f32le` of that directory to 100 dB.
- The lossless streams decode to the PCM that ffmpeg writes. The digests in
  `dts_test.go` are the SHA-256 of

  ```sh
  ffmpeg -v error -i internal/dts/testdata/xll-51.dts -f s32le -c:a pcm_s32le out.pcm
  ```

  for `xll-51`, `xll-71-residual`, `xll-core-scalable-18` and `xll-xch-61`.
  ffmpeg gives 24-bit samples left-justified in 32 bits, so the test shifts
  its samples left by eight before it hashes them. `core-51.dts` is the one
  file ffmpeg rejects, so the f32le reference is its only check.
- `xll-51.dts` also matches the six per-channel WAVE
  references, after the 1024 samples of lead-in the decoder emits while the
  first lossless frame is delayed.

## Fixtures made here

`stereo-core.dts` is a Core stream from ffmpeg's experimental encoder, and
`stereo-core.mka` the same packets in Matroska, for the parity test:

```sh
ffmpeg -v error -y -f lavfi -i "aevalsrc=0.5*sin(2*PI*440*t)|0.4*sin(2*PI*660*t):s=48000:d=0.5:c=stereo" \
  -c:a dca -strict -2 -b:a 768k -fflags +bitexact -flags:a +bitexact stereo-core.dts
ffmpeg -v error -y -f dts -i stereo-core.dts -c:a copy -fflags +bitexact stereo-core.mka
```

`xll-51.dtshd` wraps `internal/dts/testdata/xll-51.dts` in DTS-HD file chunks:
DTSHDHDR, FILEINFO, AUPR-HDR, BUILDVER and STRMDATA. No real DTS-HD file is in
the repository, so the AUPR-HDR values are made up to exercise the length and
padding: a rate of 48000, three frames of 1024 samples, an original length of
2048 samples, the channel mask of 5.1 and an initial padding of 1024 samples,
which is the lead-in of the delayed first frame. The test expects 2048 frames
that equal the raw stream's decode after its first 1024.

```sh
python3 - <<'PY'
import struct
def chunk(name, payload):
    return name.encode() + struct.pack(">Q", len(payload)) + payload
stream = open("internal/dts/testdata/xll-51.dts", "rb").read()
aupr = bytes(3) + (48000).to_bytes(3, "big") + struct.pack(">IH", 3, 1024) \
    + (2048).to_bytes(5, "big") + struct.pack(">HH", 63, 1024)
out = chunk("DTSHDHDR", bytes([0, 0, 0, 1]) + bytes(12))
out += chunk("FILEINFO", b"BeatGlow test fixture\x00")
out += chunk("AUPR-HDR", aupr)
out += chunk("BUILDVER", b"1\x00")
out += chunk("STRMDATA", stream)
open("media/container/dts/testdata/xll-51.dtshd", "wb").write(out)
PY
```

The chunk layout (a 16-byte header of an eight-character name and a
big-endian 64-bit size, and the AUPR-HDR field order) is as ffmpeg's DTS-HD
demuxer reads it. No DTS-HD file specification is public.
