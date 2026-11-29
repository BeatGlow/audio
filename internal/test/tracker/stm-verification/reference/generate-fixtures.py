"""Generate small redistributable STM effect and version fixtures."""

import argparse
from hashlib import sha256
import json
from pathlib import Path
import struct


def note(key=255, instrument=0, volume=65, command=0, param=0):
    return bytes((key, instrument << 3 | volume & 7, (volume & 0x78) << 1 | command, param))


def build(minor, events, orders, tempo=0x60):
    header = bytearray(48 + 31 * 32)
    header[:16] = b"BeatGlow fixture"
    header[20:28] = b"!Scream!"
    patterns = max(pat for pat in orders if pat < 64) + 1
    if minor < 21:
        tempo = 10 * (tempo >> 4) + (tempo & 15)
    header[28:35] = bytes((26, 2, 2, minor, tempo, patterns, 61))
    length = 64 if minor == 0 else 128
    data = header + bytes(orders) + bytes([99]) * (length - len(orders))
    for pattern in range(patterns):
        for row in range(64):
            for ch in range(4):
                data += events.get((pattern, row, ch), b"\xfc")
    data += bytes(-len(data) % 16)
    for i, (volume, rate, loop) in enumerate(((52, 8448, True), (38, 8123, False))):
        waveform = bytes(((((j * (5 + 2*i)) & 63) - 32) * 3) & 255 for j in range(137))
        header_start = 48 + i * 32
        data[header_start:header_start+8] = b"Test PCM"
        struct.pack_into("<HHHHBxH", data, header_start+14,
                         len(data)//16, len(waveform), 7 if loop else 0,
                         131 if loop else 65535, volume, rate)
        data += waveform
        data += bytes(-len(data) % 16)
    return bytes(data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    args.directory.mkdir(parents=True, exist_ok=True)
    outputs = [
        ("layout-200", 0, "st22", {
            (0, 0, 0): note(0x20, 1, command=1, param=53),
            (0, 1, 1): note(command=2, param=2),
            (0, 2, 0): note(command=4, param=0x23),
            (0, 3, 0): note(command=4, param=0),
            (0, 4, 0): b"\xfd",
            (0, 5, 0): note(command=3, param=63),
            (2, 0, 0): note(0x25, 2, 48),
            (2, 8, 1): note(command=3),
        }, [0, 1, 2, 99]),
        ("tempo-210", 10, "st22", {
            (0, 0, 0): note(0x31, 1, command=1, param=48),
            (0, 1, 0): note(command=1, param=62),
            (0, 2, 0): note(command=1, param=0),
            (0, 3, 0): note(0x28),
            (0, 7, 1): note(command=3),
        }, [0, 99]),
        ("effects-220", 20, "st22", {
            (0, 0, 0): note(0x20, 1),
            (0, 1, 0): note(command=5, param=5),
            (0, 2, 0): note(command=6, param=3),
            (0, 3, 0): note(0x25, command=7, param=6),
            (0, 4, 0): note(command=7, param=0),
            (0, 5, 0): note(command=8, param=0x34),
            (0, 6, 0): note(command=8, param=0),
            (0, 7, 0): note(command=9, param=0x21),
            (0, 8, 0): note(command=9, param=0x11),
            (0, 9, 0): note(instrument=2),
            (0, 10, 0): note(0x22),
            (0, 12, 1): note(command=3),
        }, [0, 99]),
        ("arpeggio-224", 21, "st224", {
            (0, 0, 0): note(0x20, 2),
            (0, 1, 0): note(0x20, 1, command=10, param=0x37),
            (0, 2, 0): note(0x2b, command=10, param=0x04),
            (0, 3, 0): note(0x23, command=10, param=0x02),
            (0, 5, 1): note(command=3),
        }, [0, 99]),
        ("combined-23", 21, "st23", {
            (0, 0, 0): note(0x20, 1),
            (0, 1, 0): note(command=8, param=0x25),
            (0, 2, 0): note(command=8, param=0),
            (0, 3, 0): note(command=11, param=0x02),
            (0, 4, 0): note(0x29, command=7, param=0x11),
            (0, 5, 0): note(command=7, param=0),
            (0, 6, 0): note(command=15, param=0x20),
            (0, 7, 0): note(0x2b, command=10, param=0x37),
            (0, 8, 0): note(command=12, param=0x22),
            (0, 9, 0): note(command=13, param=0x22),
            (0, 10, 0): note(command=14, param=0x22),
            (0, 11, 0): b"\xfd",
            (0, 12, 1): note(command=3),
        }, [0, 99]),
    ]
    manifest = []
    for number, (name, minor, driver, effects, orders) in enumerate(outputs, 1001):
        raw = build(minor, effects, orders)
        filename = name + ".stm"
        (args.directory / filename).write_bytes(raw)
        manifest.append({"id": number, "filename": filename, "driver": driver, "sha256": sha256(raw).hexdigest()})
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    main()
