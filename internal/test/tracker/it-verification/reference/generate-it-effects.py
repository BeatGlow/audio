#!/usr/bin/env python3
"""Build small original IT modules for native PCM comparison."""

import argparse
import struct
from pathlib import Path


def row(note=None, sample=None, command=None, param=0):
    if note is None and sample is None and command is None:
        return b"\0"
    flags = (1 if note is not None else 0) | (2 if sample is not None else 0)
    if command is not None:
        flags |= 8
    packed = bytearray((0x81, flags))
    if note is not None:
        packed.append(note)
    if sample is not None:
        packed.append(sample)
    if command is not None:
        packed.extend((ord(command) - ord("A") + 1, param))
    packed.append(0)
    return packed


def make_song(old_effects):
    rows = [
        row(60, 1, "I", 0x23),
        row(command="I"),
        row(command="I", param=0x40),
        row(command="I", param=0x04),
        row(command="N", param=0x03),
        row(command="N"),
        row(command="N", param=0x2F),
        row(command="N", param=0xF2),
        row(command="N", param=0x40),
        row(command="N"),
        row(command="S", param=0xA1),
        row(60, 1, "O", 0x01),
        row(60, 1, "O"),
        row(command="S", param=0xA2),
        row(60, 1, "O", 0x01),
        row(254),
    ]
    packed = b"".join(rows)
    header = bytearray(192)
    header[:4] = b"IMPM"
    name = b"IT effect memory old" if old_effects else b"IT effect memory new"
    header[4 : 4 + len(name)] = name
    flags = 1 | 8 | (16 if old_effects else 0)
    struct.pack_into("<8H", header, 32, 2, 0, 1, 1, 0x214, 0x214, flags, 0)
    header[48:53] = bytes((128, 128, 6, 125, 128))
    header[64:128] = bytes((32,)) + bytes((0xA0,)) * 63
    header[128] = 64
    orders = bytes((0, 255))
    sample_header_offset = len(header) + len(orders) + 8
    pattern_offset = sample_header_offset + 80
    sample_data_offset = pattern_offset + 8 + len(packed)

    sample = bytearray(80)
    sample[:4] = b"IMPS"
    sample[17:20] = bytes((64, 17, 64))
    sample[20:30] = b"Tone steps"
    sample[46] = 1  # Signed PCM.
    length = 140000
    struct.pack_into("<7I", sample, 48, length, 0, length, 8363, 0, 0, sample_data_offset)
    pcm = bytearray()
    for frame in range(length):
        period = 40 + 21 * (frame // 65536)
        value = (frame % period) * 90 // (period - 1) - 45
        pcm.append(value & 255)
    return (
        header
        + orders
        + struct.pack("<2I", sample_header_offset, pattern_offset)
        + sample
        + struct.pack("<2H4x", len(packed), len(rows))
        + packed
        + pcm
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="IT fixture directory")
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for old in (False, True):
        profile = "old" if old else "new"
        (args.output / f"beatglow-effects-{profile}.it").write_bytes(make_song(old))


if __name__ == "__main__":
    main()
