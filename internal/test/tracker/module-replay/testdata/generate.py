#!/usr/bin/env python3
"""Write four small native module fixtures from the opening of Ode to Joy."""

from math import exp, pi, sin
from pathlib import Path
from struct import pack


HERE = Path(__file__).parent
TITLE = b"Ode to Joy"
# Notes relative to C4. Each starts four rows after the previous one.
MELODY = [4, 4, 5, 7, 7, 5, 4, 2, 0, 0, 2, 4, 4, 2, 2]
PERIODS = {0: 428, 2: 381, 4: 339, 5: 320, 7: 285}
LEN = 2048
LOOP = 1536


def u16(value):
    return pack("<H", value)


def u32(value):
    return pack("<I", value)


def name(value, width):
    return value.ljust(width, b"\0")


def waveform(harmonic, phase, bits=8, tail=0.22):
    values = []
    for i in range(LEN):
        angle = 2 * pi * i / 32
        # Begin at zero and settle to a quieter, seamless loop.
        attack = min(i / 100, 1)
        decay = tail + (1 - tail) * exp(-i / 325) if i < LOOP else tail
        value = (sin(angle) + harmonic * sin(2 * angle + phase)) * attack * decay
        values.append(round((1 << (bits - 1)) * 0.53 * value))
    return values


def pcm(values, bits=8, delta=False, unsigned=False):
    if delta:
        values = [value - previous for value, previous in zip(values, [0, *values])]
    if unsigned:
        values = [value + (1 << (bits - 1)) for value in values]
    mask = (1 << bits) - 1
    if bits == 8:
        return bytes(value & mask for value in values)
    return b"".join(u16(value & mask) for value in values)


def mod_event(period=0, sample=0, fx=0, param=0):
    return bytes((sample & 0xF0 | period >> 8, period & 255, (sample & 15) << 4 | fx, param))


def make_mod():
    sample = name(b"Paula reed", 22) + pack(">HBBHH", LEN // 2, 1, 43, LOOP // 2, (LEN - LOOP) // 2)
    header = name(TITLE, 20) + sample + 30 * bytes(30) + bytes((1, 127)) + bytes(128) + b"M.K."
    pattern = bytearray(1024)

    def cell(row, channel, event):
        offset = 4 * (4 * row + channel)
        pattern[offset:offset + 4] = event

    for index, key in enumerate(MELODY):
        cell(index * 4, 0, mod_event(PERIODS[key], 1))
    cell(0, 1, mod_event(PERIODS[0], 1, 12, 19))
    cell(16, 1, mod_event(PERIODS[2], 1, 12, 19))
    cell(32, 1, mod_event(PERIODS[0], 1, 12, 19))
    cell(60, 0, mod_event(fx=12))
    cell(60, 1, mod_event(fx=12))
    cell(0, 3, mod_event(fx=15, param=125))
    return header + pattern + pcm(waveform(0.32, 0))


def make_xm():
    header = (
        b"Extended Module: " + name(TITLE, 20) + b"\x1a" + name(b"BeatGlow", 20)
        + u16(0x104) + u32(276) + pack("<8H", 1, 0, 1, 1, 1, 1, 6, 125) + bytes(256)
    )
    cells = [b"\x80"] * 64
    for index, key in enumerate(MELODY):
        cells[index * 4] = bytes((49 + key, 1, 0x3C, 0, 0))
        cells[index * 4 + 3] = bytes((0x81, 97))
    pattern = b"".join(cells)
    instrument = bytearray(263)
    instrument[:33] = u32(len(instrument)) + name(b"Two reeds", 22) + b"\0" + u16(2) + u32(40)
    instrument[33+53:129] = bytes((1,)) * (96-53)
    for i, (tick, level) in enumerate([(0, 8), (2, 64), (8, 40), (14, 0)]):
        instrument[129+4*i:133+4*i] = pack("<HH", tick, level)
    instrument[225], instrument[227], instrument[233] = 4, 2, 3

    def sample(sample_name, pan, width, fine):
        return pack("<IIIBbBBbB", LEN*width, LOOP*width, (LEN-LOOP)*width, 55, fine,
                    1 | (16 if width == 2 else 0), pan, 0, 0) + name(sample_name, 22)

    return (
        header + u32(9) + b"\0" + u16(64) + u16(len(pattern)) + pattern + instrument
        + sample(b"Lower keys", 72, 1, 0) + sample(b"Upper keys", 184, 2, -12)
        + pcm(waveform(0.12, 0), delta=True) + pcm(waveform(0.55, 0.1, 16), 16, delta=True)
    )


def make_s3m():
    header = bytearray(96)
    header[:28] = name(TITLE, 28)
    header[28:30] = bytes((26, 16))
    header[32:44] = pack("<6H", 4, 1, 1, 0, 0x1320, 2)
    header[44:54] = b"SCRM" + bytes((64, 6, 125, 0xB0, 0, 252))
    header[64:96] = bytes((0,)) + bytes((255,))*31
    sample_offset, pattern_offset, wave_offset = 144, 224, 384
    tables = bytes((254, 0, 255, 255)) + u16(sample_offset//16) + u16(pattern_offset//16)
    tables += bytes((0x28,)) + bytes(31)
    sample = bytearray(80)
    sample[:16] = bytes((1,)) + name(b"REEDS.RAW", 12) + bytes(1) + u16(wave_offset//16)
    sample[16:36] = pack("<IIIBBBB I", LEN, LOOP, LEN, 48, 0, 0, 7, 8363)
    sample[48:80] = name(b"Stereo reed", 28) + b"SCRS"
    cells = [b"\0"] * 64
    for index, key in enumerate(MELODY):
        cells[index * 4] = bytes((0x60, 0x40+key, 1, 47, 0))
    cells[0] = bytes((0xE0, 0x44, 1, 47, 1, 6, 0))
    cells[60] = bytes((0x20, 254, 0, 0))
    packed = b"".join(cells)
    data = (header + tables).ljust(sample_offset, b"\0") + sample
    data = data.ljust(pattern_offset, b"\0") + u16(2+len(packed)) + packed
    return data.ljust(wave_offset, b"\0") + pcm(waveform(0.15, 0, 16, tail=0.13), 16, unsigned=True) + pcm(waveform(0.67, 0.4, 16, tail=0.13), 16, unsigned=True)


def make_it():
    header = bytearray(192)
    header[:30] = b"IMPM" + name(TITLE, 26)
    header[32:46] = pack("<7H", 3, 0, 1, 1, 0x214, 0x214, 1)
    header[48:54] = bytes((128, 48, 6, 125, 128, 0))
    header[64:128] = bytes((32,)) + bytes((255,))*63
    header[128:192] = bytes((64,))*64
    sample_offset, pattern_offset, wave_offset = 208, 288, 464
    tables = bytes((254, 0, 255)) + u32(sample_offset) + u32(pattern_offset)
    sample = bytearray(80)
    sample[:20] = b"IMPS" + name(b"REED.RAW", 12) + bytes((0, 64, 0x11, 46))
    sample[20:48] = name(b"Impulse reed", 26) + bytes((1, 0))
    sample[48:76] = pack("<7I", LEN, LOOP, LEN, 16726, 0, 0, wave_offset)
    cells = [b"\0"] * 64
    previous = -1
    for index, key in enumerate(MELODY):
        pan = 139 if index < 8 else 182
        if key == previous:
            cells[index * 4] = bytes((0x81, 0x34, pan, 0))
        else:
            cells[index * 4] = bytes((0x81, 0x07, 48+key, 1, pan, 0))
        previous = key
    cells[60] = bytes((0x81, 1, 254, 0))
    packed = b"".join(cells)
    data = (header + tables).ljust(sample_offset, b"\0") + sample
    data = data.ljust(pattern_offset, b"\0") + u16(len(packed)) + u16(64) + bytes(4) + packed
    assert len(data) <= wave_offset
    return data.ljust(wave_offset, b"\0") + pcm(waveform(0.43, 0))


if __name__ == "__main__":
    for kind, build in [(kind, globals()["make_" + kind]) for kind in ("mod", "xm", "s3m", "it")]:
        (HERE / ("ode-to-joy." + kind)).write_bytes(build())
