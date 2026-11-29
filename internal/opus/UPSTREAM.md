# Opus packet decoder

The `pion` directory forks the decoding path of
[Pion Opus v0.1.0](https://github.com/pion/opus/tree/eb60bfd0e51a58e122fcfd0c0df027b014db7daa)
at revision `eb60bfd0e51a58e122fcfd0c0df027b014db7daa`. See
[LICENSE.md](pion/LICENSE.md) for the MIT terms and the source headers for
Pion's attribution.

The fork retains the library's Opus packet framing, entropy decoding, SILK,
CELT, hybrid decoding, and resampling. Imports point to this repository.
The encoder files and encoder-only branches in CELT allocation and PVQ
were omitted. The framing parser handles regular and self-delimited packets
using [RFC 6716 Appendix B](https://www.rfc-editor.org/rfc/rfc6716.html#appendix-B).

The adapter in `decoder.go` parses OpusHead, decodes each elementary stream
with its own state, and applies channel routing and output gain. It returns
borrowed Float32 planes at 48 kHz. The container applies codec delay and
discard padding.

Mapping family 0 covers mono and stereo. Family 1 covers one through eight
speakers in Vorbis order. Family 255 reads discrete channels and retains the
existing mono and stereo labels for one- and two-channel streams. Ambisonics
families 2 and 3 are currently unsupported. [RFC 7845 channel mappings](https://www.rfc-editor.org/rfc/rfc7845.html#section-5.1.1)

## Fixtures

FFmpeg 9.0.2 with libopus encoded synthesized tones. The first eight packets
are stored after the 19-byte OpusHead, each prefixed by its unsigned
big-endian 16-bit length. A separate FFmpeg decode supplied the reference
tone amplitudes in the test. The amplitudes compare the same coded-frame
window after accounting for OpusHead pre-skip.

Run this from a scratch directory to reproduce the source Ogg files.

```sh
mono='0.4*sin(2*PI*500*t):s=48000:d=0.16:c=mono'
stereo='0.4*sin(2*PI*500*t)|0.2*sin(2*PI*900*t):s=48000:d=0.16:c=stereo'
encode() {
  ffmpeg -v error -f lavfi -i "aevalsrc=$2" -c:a libopus \
    -application "$3" -b:a "$4" -cutoff "$5" -frame_duration 20 -vbr off "$1.ogg"
  ffprobe -v error -show_packets -show_streams -show_data -of json "$1.ogg" > "$1.json"
}
encode silk "$mono" voip 12k 8000
encode celt "$stereo" lowdelay 96k 20000
encode hybrid "$stereo" voip 32k 20000

python3 - <<'PY'
import json
from pathlib import Path

def bytes_from_dump(value):
    rows = (line.split(": ", 1)[1] for line in value.splitlines() if ":" in line)
    return bytes.fromhex(" ".join(row.split("  ", 1)[0] for row in rows))

for mode in ("silk", "celt", "hybrid"):
    info = json.loads(Path(mode + ".json").read_text())
    head = bytes_from_dump(info["streams"][0]["extradata"])
    packets = [bytes_from_dump(packet["data"]) for packet in info["packets"][:8]]
    payload = b"".join(len(packet).to_bytes(2, "big") + packet for packet in packets)
    Path(mode + ".opuspack").write_bytes(head + payload)
PY
```
