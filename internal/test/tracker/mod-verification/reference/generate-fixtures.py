#!/usr/bin/env python3
"""Build the original, redistributable MOD verification fixtures."""

import math
from pathlib import Path
import struct


ROOT = Path(__file__).parent / "testdata"


def wave(length):
    return bytes(round(96 * math.sin(i * math.tau / 32)) & 255 for i in range(length))


def sample(header, slot, name, length, fine, volume, start, loop):
    offset = 20 + 30 * (slot - 1)
    header[offset:offset + len(name)] = name.encode("ascii")
    struct.pack_into(">HBBHH", header, offset + 22, length // 2, fine & 15, volume, start // 2, loop // 2)


def cell(pattern, row, channel, *, period=0, slot=0, effect=0, argument=0):
    at = (row * 4 + channel) * 4
    pattern[at:at + 4] = bytes((
        (slot & 0xF0) | (period >> 8),
        period & 255,
        ((slot & 15) << 4) | effect,
        argument,
    ))


def make_header(title, orders):
    head = bytearray(1084)
    head[:len(title)] = title.encode("ascii")
    head[950:952] = bytes((len(orders), 127))
    head[952:952 + len(orders)] = bytes(orders)
    head[1080:] = b"M.K."
    return head


def calibration():
    head = make_header("Mixer calibration", [0])
    sample(head, 1, "Single cycle", 64, 0, 64, 0, 64)
    p = bytearray(1024)
    for ch in (0, 1):
        cell(p, 0, ch, period=428, slot=1)
    return head + p + wave(64)


def commands():
    head = make_header("PAL baseline gates", [0, 1, 2])
    sample(head, 1, "Sustaining loop", 2048, 2, 50, 512, 1536)
    sample(head, 31, "Impulse and rest", 256, -1, 32, 0, 2)
    p0, p1, p2 = (bytearray(1024) for _ in range(3))
    cell(p0, 0, 0, period=428, slot=1)
    cell(p0, 0, 1, period=508, slot=1)
    cell(p0, 0, 2, period=428, slot=31)
    cell(p0, 0, 3, effect=15, argument=4)
    cell(p0, 1, 0, period=381, effect=3, argument=10)
    cell(p0, 2, 0, effect=3)
    cell(p0, 3, 0, effect=1, argument=2)
    cell(p0, 4, 0, effect=1)
    cell(p0, 5, 0, effect=2, argument=3)
    cell(p0, 6, 0, effect=10, argument=2)
    cell(p0, 7, 0, effect=10)
    cell(p0, 8, 0, period=428, slot=1, effect=9, argument=2)
    cell(p0, 9, 0, period=428, effect=9)
    cell(p0, 10, 0, period=428)
    cell(p0, 10, 3, effect=15, argument=150)
    cell(p0, 11, 1, effect=11, argument=2)
    cell(p0, 11, 2, effect=13, argument=2)
    cell(p2, 2, 0, period=428, slot=1, effect=12, argument=32)
    cell(p2, 3, 2, period=508, slot=31)
    impulse = bytes((0, 0, 112, 128, 16, 240)) + bytes(250)
    return head + p0 + p1 + p2 + wave(2048) + impulse


def melody():
    head = make_header("Ode to Joy", [0, 1, 2])
    sample(head, 1, "Paula reed", 2048, 1, 42, 512, 1536)
    sample(head, 2, "Soft pulse", 256, 0, 25, 0, 2)
    p0, p1, p2 = (bytearray(1024) for _ in range(3))
    notes = (339, 339, 320, 285, 285, 320, 339, 381, 428, 428, 381, 339, 339, 381, 381)
    for index, period in enumerate(notes):
        row = index * 4
        pattern = p0 if row < 32 else p2
        cell(pattern, row, 0, period=period, slot=1)
        if index % 2 == 0:
            cell(pattern, row, 2, period=428, slot=2)
    cell(p0, 0, 1, period=856, slot=1, effect=12, argument=21)
    cell(p0, 0, 3, effect=15, argument=5)
    cell(p0, 5, 1, effect=1, argument=3)
    cell(p0, 6, 1, effect=2, argument=3)
    cell(p0, 9, 1, period=762, effect=3, argument=7)
    cell(p0, 10, 1, effect=3)
    cell(p0, 13, 1, effect=10, argument=2)
    cell(p0, 14, 1, effect=10)
    cell(p0, 16, 1, period=762, slot=1, effect=9, argument=2)
    cell(p0, 24, 1, period=856, slot=1, effect=12, argument=21)
    cell(p0, 31, 1, effect=11, argument=2)
    cell(p0, 31, 2, effect=13, argument=0x32)
    cell(p2, 32, 1, period=856, slot=1, effect=12, argument=21)
    cell(p2, 32, 3, effect=15, argument=114)
    cell(p2, 48, 1, period=762, slot=1, effect=12, argument=18)
    for row in (57, 58, 59):
        for channel in (0, 1):
            cell(p2, row, channel, effect=10, argument=3)
    for channel in (0, 1):
        cell(p2, 60, channel, effect=12)
    reed = bytearray(2048)
    for i in range(len(reed)):
        phase = i * math.tau / 32
        attack = min(1, i / 64)
        level = 0.37 + 0.63 * (1 - i / 512) ** 2 if i < 512 else 0.37
        reed[i] = round(65 * (math.sin(phase) + 0.25 * math.sin(2 * phase)) * attack * level) & 255
    pulse = bytes(round(75 * math.sin(i * math.tau / 64) * (1 - i / 256) ** 2) & 255 for i in range(256))
    return head + p0 + p1 + p2 + reed + pulse


def extended_commands():
    head = make_header("PAL effect gates", [0, 1])
    sample(head, 1, "Effect source", 2048, 0, 40, 512, 1536)
    p0, p1 = bytearray(1024), bytearray(1024)
    for channel, period in enumerate((428, 508, 570)):
        cell(p0, 0, channel, period=period, slot=1)
    cell(p0, 0, 3, effect=0xF, argument=4)
    cell(p0, 1, 0, effect=4, argument=0x47)
    cell(p0, 1, 1, effect=7, argument=0x75)
    cell(p0, 1, 2, argument=0x37)
    cell(p0, 2, 0, effect=0xE, argument=0x45)
    cell(p0, 2, 1, effect=0xE, argument=0x75)
    cell(p0, 3, 0, effect=4)
    cell(p0, 3, 1, effect=7)
    cell(p0, 3, 2, effect=0xE, argument=0x31)
    cell(p0, 4, 0, effect=6, argument=2)
    cell(p0, 4, 1, period=480, effect=7, argument=0x26)
    cell(p0, 4, 2, period=508, effect=3, argument=7)
    cell(p0, 5, 0, effect=0xE, argument=0x13)
    cell(p0, 5, 1, effect=0xE, argument=0x26)
    cell(p0, 5, 2, period=428, effect=5, argument=0x20)
    cell(p0, 6, 0, effect=0xE, argument=0xA3)
    cell(p0, 6, 1, effect=0xE, argument=0xB6)
    cell(p0, 7, 0, period=428, effect=0xE, argument=0x5D)
    cell(p0, 8, 0, effect=0xE, argument=0x60)
    cell(p0, 8, 1, period=508, effect=0xE, argument=0x92)
    cell(p0, 8, 3, effect=0xE, argument=0x00)
    cell(p0, 9, 0, effect=0xE, argument=0x61)
    cell(p0, 9, 1, effect=0xE, argument=0xC2)
    cell(p0, 9, 2, period=381, effect=0xE, argument=0xD2)
    cell(p0, 9, 3, effect=0xE, argument=0x01)
    cell(p0, 10, 0, effect=0xE, argument=0xA3)
    cell(p0, 10, 1, period=480, slot=1, effect=0xE, argument=0xD2)
    cell(p0, 10, 2, effect=0xE, argument=0x91)
    cell(p0, 10, 3, effect=0xE, argument=0xE1)
    cell(p0, 11, 0, effect=0xE, argument=0xFF)
    cell(p0, 11, 2, effect=0xE, argument=0x81)
    cell(p0, 11, 3, effect=8, argument=0x40)
    cell(p0, 12, 0, effect=0xE, argument=0xF0)
    cell(p0, 13, 3, effect=0xD)
    cell(p1, 0, 0, period=428, slot=1)
    cell(p1, 1, 3, effect=0xD)
    return head + p0 + p1 + wave(2048)


def mixer_commands():
    head = make_header("Paula DMA and filter", [0])
    sample(head, 1, "Original waveform", 8192, 0, 36, 2048, 4096)
    sample(head, 2, "Replacement waveform", 512, 0, 36, 0, 512)
    sample(head, 3, "First pass then loop", 512, 0, 36, 0, 64)
    pattern = bytearray(1024)
    cell(pattern, 0, 0, period=428, slot=1)
    cell(pattern, 0, 1, period=428, slot=3)
    cell(pattern, 1, 0, slot=2)
    cell(pattern, 8, 3, effect=0xE, argument=0)
    cell(pattern, 12, 3, effect=0xE, argument=1)
    cell(pattern, 14, 0, effect=0xE, argument=0xFF)
    cell(pattern, 15, 0, effect=0xE, argument=0xF0)
    cell(pattern, 16, 3, effect=0xD)
    pulse = bytes(96 if i % 4 < 2 else 160 for i in range(512))
    preloop = pulse[:64] + bytes([72] * 448)
    return head + pattern + wave(8192) + pulse + preloop


if __name__ == "__main__":
    ROOT.mkdir(exist_ok=True)
    (ROOT / "calibration.mod").write_bytes(calibration())
    (ROOT / "baseline-check.mod").write_bytes(commands())
    (ROOT / "ode-to-joy-effects.mod").write_bytes(melody())
    (ROOT / "effects-check.mod").write_bytes(extended_commands())
    (ROOT / "mixer-check.mod").write_bytes(mixer_commands())
