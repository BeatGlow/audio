# Large test fixtures

Fixtures over 1 MB live here. Git LFS stores them (see `.gitattributes`), and
this directory has its own `go.mod`, so it stays out of the published module.
Tests that read these files skip when a file is missing or still an LFS
pointer; run `git lfs pull` to fetch them.

## flac

`cellar-subset-55.flac` is `subset/55 - file 48-53 combined.flac` from the
[IETF CELLAR FLAC test files](https://github.com/ietf-wg-cellar/flac-test-files)
at commit aa7b0c6cf32994c106ae517a08134c28a96ff5b2 (CC0 1.0), unchanged. It has
about 78 MiB of leading metadata. `media/container/flac`
(`TestLargeLeadingMetadata`) checks the frame count and PCM MD5 against its
STREAMINFO.

## dts

Ten-second stream copies of real-world DTS streams, cut on frame boundaries:

```sh
ffmpeg -i input.mkv -map 0:a:0 -c:a copy -f dts full-ma.dts
ffmpeg -i full-ma.dts -t 10 -c:a copy -f dts dtshd-ma-51-24-48000.dts
ffmpeg -i input.dts -t 10 -c:a copy -f dts dts-core-stereo-44100.dts
```

| File | Content | Check |
| --- | --- | --- |
| `dtshd-ma-51-24-48000.dts` | DTS-HD Master Audio, 5.1, 24-bit, 48 kHz | Lossless decode byte-identical to ffmpeg (WAVE channel order) |
| `dts-core-stereo-44100.dts` | DTS Core, stereo, 44.1 kHz, 16-bit big-endian packing | Agrees with ffmpeg to 90 dB per 512-frame block, except near silence and full-scale peaks |

`media/container/dts` (`TestRealWorldStreams`) holds the expected PCM hashes.

## sst6502

The [SingleStepTests](https://github.com/SingleStepTests/65x02) suite for the
NMOS 6502 (`6502/v1`, MIT license), converted to one compact binary file per
opcode. Regenerate them from a checkout of that repository:

```sh
go run ./sst6502/convert -json /path/to/65x02/6502/v1 -out sst6502
```

The format is described in `sst6502/convert/format.go`. `TestSingleStep` in
`media/sequencer/sid/internal/mos6510` runs the tests.
