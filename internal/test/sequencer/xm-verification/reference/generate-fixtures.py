#!/usr/bin/env python3
"""Generate original XM fixtures without third-party samples."""

import math
from pathlib import Path
import struct

ROOT = Path(__file__).parent / "testdata"
CHANNELS = 4
PATTERN_ROWS = 64


def header(title, orders, speed=5, tempo=125):
    return (
        b"Extended Module: " + title.encode().ljust(20, b"\0") + b"\x1a"
        + b"BeatGlow".ljust(20, b"\0") + struct.pack("<HI8H", 0x0104, 276,
            len(orders), 0, CHANNELS, max(orders) + 1, 1, 1, speed, tempo)
        + bytes(orders).ljust(256, b"\0")
    )


def pattern(events, rows=PATTERN_ROWS):
    body = bytearray(rows * CHANNELS * 5)
    for (row, channel), event in events.items():
        offset = (row * CHANNELS + channel) * 5
        body[offset:offset + 5] = bytes(event)
    return struct.pack("<IBHH", 9, 0, rows, len(body)) + body


def instrument(calibration=False):
    length, loop = 2048, 1024
    raw = bytearray(263)
    raw[:33] = struct.pack("<I22sBHI", 263, b"BeatGlow reed", 0, 2, 40)
    raw[33 + 52:129] = bytes([1]) * 44
    points = [(0, 14), (2, 64), (4, 58), (10, 0)] if not calibration else []
    for index, (tick, level) in enumerate(points):
        struct.pack_into("<HH", raw, 129 + 4 * index, tick, level)
    if points:
        raw[225], raw[227], raw[233] = len(points), 2, 3

    def sample(name, width, pan, finish):
        metadata = struct.pack("<IIIBbBBbB22s", length * width, loop * width,
                               (length - loop) * width, 54, finish, 1 | (16 if width == 2 else 0),
                               pan, 0, 0, name)
        last, payload = 0, bytearray()
        for i in range(length):
            t = i * math.tau / 32
            attack = min(1, i / 64) if not calibration else 1
            shaped = attack * (0.56 * math.sin(t) + 0.10 * math.sin(2 * t))
            current = round((1 << (8*width - 1)) * shaped)
            delta = current - last
            last = current
            payload.extend((delta & ((1 << (8 * width)) - 1)).to_bytes(width, "little"))
        return metadata, payload

    left, left_payload = sample(b"PCM 8-bit", 1, 64, 13)
    right, right_payload = sample(b"PCM 16-bit", 2, 192, -11)
    return raw + left + right + left_payload + right_payload


def original():
    events = {}
    for channel, note in enumerate((49, 61)):
        events[0, channel] = (note, 1, 0, 0, 0)
    return header("XM mixer calibration", [0]) + pattern(events) + instrument(calibration=True)


def effects():
    p0 = {}
    p2 = {}
    p0[0, 0] = (49, 1, 0, 0, 0)
    p0[0, 1] = (61, 1, 0, 0, 0)
    p0[0, 3] = (0, 0, 0, 0x0f, 5)
    p0[1, 0] = (55, 0, 0xf2, 3, 255)
    p0[1, 1] = (67, 0, 0xf4, 0, 0)
    p0[2, 0] = (0, 0, 0xf0, 0, 0)
    p0[2, 1] = (0, 0, 0, 3, 0)
    p0[3, 0] = (0, 0, 0, 1, 3)
    p0[4, 0] = (0, 0, 0, 1, 0)
    p0[5, 0] = (0, 0, 0, 2, 6)
    p0[6, 0] = (0, 0, 0, 2, 0)
    p0[7, 0] = (0, 0, 0x64, 0, 0)
    p0[8, 0] = (0, 0, 0x73, 0, 0)
    p0[9, 0] = (49, 1, 0, 9, 2)
    p0[10, 0] = (49, 1, 0, 9, 0)
    p0[11, 0] = (0, 0, 0x40, 10, 2)
    p0[12, 0] = (0, 0, 0, 10, 0)
    p0[13, 0] = (0, 0, 0, 12, 44)
    p0[13, 3] = (0, 0, 0, 15, 150)
    p0[14, 0] = (97, 0, 0, 0, 0)
    p0[16, 1] = (97, 0, 0, 0, 0)
    p0[16, 2] = (0, 0, 0, 11, 2)
    p0[16, 3] = (0, 0, 0, 13, 2)
    return header("XM baseline commands", [0, 1, 2]) + pattern(p0) + pattern({}) + pattern(p2, 8) + instrument()


def melody():
    notes = [
        (76, 4), (71, 2), (72, 2), (74, 4), (72, 2), (71, 2), (69, 4),
        (69, 2), (72, 2), (76, 4), (74, 2), (72, 2), (71, 6),
        (72, 2), (74, 4), (76, 4), (72, 4), (69, 4), (69, 4),
    ]
    p0, p2, row = {}, {}, 0
    for note, duration in notes:
        dest = p0 if row < 32 else p2
        dest[row, 0] = (note - 11, 1, 0, 0, 0)
        row += duration
    p0[0, 1] = (46, 1, 0, 12, 32)
    p0[0, 3] = (0, 0, 0, 15, 5)
    p0[5, 1] = (0, 0, 0, 1, 3)
    p0[6, 1] = (0, 0, 0, 2, 3)
    p0[8, 1] = (50, 0, 0xf2, 3, 5)
    p0[9, 1] = (0, 0, 0, 3, 0)
    p0[12, 1] = (0, 0, 0x62, 0, 0)
    p0[13, 1] = (0, 0, 0x72, 0, 0)
    p0[16, 1] = (46, 1, 0x28, 9, 2)
    p0[24, 1] = (46, 1, 0x28, 9, 0)
    p0[26, 1] = (0, 0, 0, 10, 2)
    p0[31, 2] = (0, 0, 0, 11, 2)
    p0[31, 3] = (0, 0, 0, 13, 0x32)
    p2[32, 1] = (46, 1, 0, 12, 24)
    p2[32, 3] = (0, 0, 0, 15, 132)
    p2[row, 0] = (97, 0, 0, 0, 0)
    p2[row, 1] = (97, 0, 0, 0, 0)
    return header("Korobeiniki", [0, 1, 2]) + pattern(p0) + pattern({}) + pattern(p2) + instrument()


if __name__ == "__main__":
    ROOT.mkdir(exist_ok=True)
    for name, generate in (("calibration", original), ("baseline-check", effects), ("korobeiniki", melody)):
        (ROOT / (name + ".xm")).write_bytes(generate())
