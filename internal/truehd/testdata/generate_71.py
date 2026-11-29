"""Generate TrueHD 7.1 fixtures and their independent PCM references."""

import argparse
import math
from pathlib import Path
import re
import struct


FRAMES_PER_UNIT = 40
UNITS = 20
RANGES = ((0, 1), (2, 5), (6, 7))
TONES = (400, 500, 600, 60, 701, 802, 903, 1004)
NATIVE_ORDER = range(8)
WAVE_ORDER = (0, 1, 2, 3, 6, 7, 4, 5)


class Bits:
    def __init__(self):
        self.bits = []

    def add(self, width, value):
        assert 0 <= value < (1 << width)
        self.bits.extend((value >> i) & 1 for i in reversed(range(width)))

    def word_aligned_bytes(self):
        padded = self.bits + [0] * (-len(self.bits) % 16)
        return bytes(
            sum(bit << (7 - i) for i, bit in enumerate(padded[start:start + 8]))
            for start in range(0, len(padded), 8)
        )


def crc(value, width, polynomial, bits):
    mask = (1 << width) - 1
    for bit in bits:
        value = ((value << 1) ^ (value >> (width - 1)) * polynomial ^ bit) & mask
    return value


def bits_of(data):
    return (byte >> i & 1 for byte in data for i in reversed(range(8)))


def xor_bytes(data):
    value = 0
    for byte in data:
        value ^= byte
    return value


def major_sync(objects):
    header = bytearray(26)
    header[:10] = bytes.fromhex("f8726fba 0007804f b752")
    header[14:18] = bytes.fromhex("ba00 43 fc" if objects else "ba00 30 7c")
    return header + crc(0, 16, 0x2D, bits_of(header)).to_bytes(2, "big")


def write_restart(bits, syntax, first, last, unit, seed, lossless):
    bits.add(14, syntax)
    bits.add(16, unit * FRAMES_PER_UNIT)
    bits.add(4, first)
    bits.add(4, last)
    bits.add(4, last)
    bits.add(4, 0)  # Noise-channel shift.
    bits.add(23, seed)
    bits.add(4, 0)  # Maximum output shift.
    bits.add(5, 31 if syntax == 0x31EC else 24)
    bits.add(5, 31 if syntax == 0x31EC else 23)
    bits.add(5, 31 if syntax == 0x31EC else 23)
    bits.add(1, 0)  # Per-block checksum absent.
    bits.add(8, lossless)
    bits.add(16, 0)  # Timing, reserved bits and heavy DRC.
    for channel in range(last + 1):
        bits.add(6, channel)
    bits.add(8, crc(0, 8, 0x1D, bits.bits[2:]))


def write_block_parameters(bits, first, last):
    bits.add(1, 0)  # Keep default parameter flags.
    bits.add(1, 1)  # New block size.
    bits.add(9, FRAMES_PER_UNIT)
    bits.add(1, int(first == 6))  # Only the B layer uses a matrix.
    if first == 6:
        bits.add(4, 1)  # One identity primitive targeting BL.
        bits.add(4, 6)
        bits.add(4, 0)  # Whole-number coefficient.
        bits.add(1, 0)
        for channel in NATIVE_ORDER:
            bits.add(1, int(channel == 6))
            if channel == 6:
                bits.add(2, 1)
        bits.add(4, 7)  # Adds the dither-table value at integer PCM scale.
    bits.add(2, 0)  # Output shifts and quantisers remain zero.
    for _ in range(first, last + 1):
        bits.add(1, 1)
        bits.add(3, 0)  # No filters or offset.
        bits.add(2, 0)  # Raw residuals.
        bits.add(5, 24)


def segment(first, last, frames, restart, unit, lossless, dither, seed):
    bits = Bits()
    bits.add(1, int(restart))  # Block header exists.
    if restart:
        bits.add(1, 1)  # Restart header exists.
        syntax = 0x31EB if first == 6 else 0x31EA
        write_restart(bits, syntax, first, last, unit, seed, lossless)
        write_block_parameters(bits, first, last)
    for i, row in enumerate(frames):
        for channel in range(first, last + 1):
            value = row[channel]
            if channel == 6:
                value -= dither[(3 * i + 1) % len(dither)]
            bits.add(24, value + (1 << 23))
    bits.add(1, 1)  # Last block in this segment.
    return protect(bits.word_aligned_bytes())


def protect(data):
    return data + bytes((xor_bytes(data) ^ 0xA9, crc(0xA2, 8, 0x63, bits_of(data))))


def object_segment(restart, unit, protected):
    bits = Bits()
    bits.add(1, int(restart))
    if restart:
        bits.add(1, 1)
        write_restart(bits, 0x31EC, 8, 9, unit, 0, 0)
    # Only the boundary and checksum of this object payload are meaningful.
    # Decoding it as audio would be an error.
    bits.add(16, 0x7C8D)
    data = bits.word_aligned_bytes()
    return protect(data) if protected else data


def encode(samples, lut, objects=False):
    encoded = bytearray()
    accum = [0, 0, 0]
    for unit in range(UNITS):
        restart = unit % 16 == 0
        if restart:
            seed = 0x329ACD + unit
        restart_seed = seed
        dither = []
        for _ in range(64):
            top = seed >> 15
            dither.append(lut[top])
            seed = ((seed << 8) ^ top ^ (top << 5)) & 0x7FFFFF
        first_frame = unit * FRAMES_PER_UNIT
        frames = samples[first_frame:first_frame + FRAMES_PER_UNIT]
        sync = major_sync(objects) if restart else b""
        payload = bytearray()
        directory = bytearray()
        for i, (first, last) in enumerate(RANGES):
            lossless = xor_bytes((accum[i] & 0xFFFFFFFF).to_bytes(4, "little")) if restart else 0
            payload += segment(first, last, frames, restart, unit, lossless, dither, restart_seed if i == 2 else 0)
            entry = (0x2000 if restart else 0x6000) | (len(payload) // 2)
            directory += entry.to_bytes(2, "big")
            if restart:
                accum[i] = 0
            for row in frames:
                for channel in range(last + 1):
                    accum[i] ^= (row[channel] & 0xFFFFFF) << channel
        if objects:
            protected = unit % 2 == 0
            payload += object_segment(restart, unit, protected)
            entry = (len(payload) // 2) | (0 if restart else 0x4000)
            if protected:
                entry |= 0x2000
            directory += entry.to_bytes(2, "big")
        size_words = (4 + len(sync) + len(directory) + len(payload)) // 2
        timing = (first_frame - FRAMES_PER_UNIT) & 0xFFFF
        parity = xor_bytes(struct.pack(">HH", size_words, timing) + directory)
        check = ((parity ^ (parity >> 4)) & 15) ^ 15
        encoded += struct.pack(">HH", (check << 12) | size_words, timing)
        encoded += sync + directory + payload
    return encoded


def write_pcm(path, samples, channel_order):
    path.write_bytes(b"".join(
        row[channel].to_bytes(3, "little", signed=True)
        for row in samples for channel in channel_order
    ))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path)
    destination = parser.parse_args().destination
    destination.mkdir(parents=True, exist_ok=True)
    # Reuse the pinned upstream dither table while the source tones and
    # the expected PCM are generated independently of the Go decoder.
    dither_source = Path(__file__).resolve().parents[1] / "dither.go"
    table = dither_source.read_text().split("var ditherLUT = [256]int8{", 1)[1].split("}", 1)[0]
    lut = [int(value) for value in re.findall(r"-?\d+", table)]
    assert len(lut) == 256
    samples = [
        [round(1024 * math.sin(2 * math.pi * frame * tone / 48000)) << 8 for tone in TONES]
        for frame in range(UNITS * FRAMES_PER_UNIT)
    ]
    (destination / "48000-71.thd").write_bytes(encode(samples, lut))
    (destination / "48000-71-objects.thd").write_bytes(encode(samples, lut, objects=True))
    write_pcm(destination / "48000-71-native.pcm", samples, NATIVE_ORDER)
    write_pcm(destination / "48000-71-wave.pcm", samples, WAVE_ORDER)


if __name__ == "__main__":
    main()
