#!/usr/bin/env python3
"""Write the original NoiseTracker register trace inputs to a scratch directory."""

import argparse
from pathlib import Path


def write_module(path, name, pattern_count, restart, cells):
    data = bytearray(1084 + 1024 * pattern_count + 64)
    data[:len(name)] = name.encode("ascii")
    data[42:50] = bytes((0, 32, 7, 64, 0, 0, 0, 32))
    data[950:952] = bytes((pattern_count, restart))
    data[952:952 + pattern_count] = bytes(range(pattern_count))
    data[1080:1084] = b"N.T."
    for pattern, row, channel, sample, period, effect, param in cells:
        at = 1084 + 1024 * pattern + 16 * row + 4 * channel
        data[at:at + 4] = bytes((
            (sample & 0xF0) | (period >> 8),
            period & 255,
            ((sample & 15) << 4) | effect,
            param,
        ))
    data[-64:] = b"\x40" * 64
    path.write_bytes(data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    write_module(args.output / "noise-pitch.mod", "noise-pitch", 1, 0, (
        (0, 0, 0, 1, 413, 4, 0x47),
        (0, 0, 1, 0, 0, 0xF, 3),
        (0, 1, 0, 0, 0, 4, 3),
        (0, 2, 0, 0, 373, 3, 64),
    ))
    write_module(args.output / "noise-flow.mod", "noise-flow", 3, 1, (
        (0, 0, 0, 0, 0, 0xF, 255),
        (0, 0, 1, 0, 0, 0xD, 0x25),
        (1, 0, 0, 0, 0, 0xF, 0),
        (1, 1, 0, 0, 0, 0xE, 0x20),
        (1, 2, 0, 0, 0, 0xD, 0x61),
        (2, 0, 0, 0, 0, 0xE, 0xE1),
        (2, 1, 0, 0, 0, 0xD, 0x50),
    ))


if __name__ == "__main__":
    main()
