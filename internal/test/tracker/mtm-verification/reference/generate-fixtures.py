#!/usr/bin/env python3
"""Build the redistributable MultiTracker fixtures."""

import argparse
from pathlib import Path
from struct import pack
from math import cos, sin, pi

ROWS = 64


def mtm(title, samples, tracks, patterns, orders, *, rows=ROWS, pans=(2, 13, 6, 9)):
    header = pack('<3sB20sHBBHBBBB32s', b'MTM', 0x10, title.encode('ascii'),
                  len(tracks), len(patterns) - 1, len(orders) - 1, 0,
                  len(samples), 0, rows, len(pans), bytes(pans))
    body = bytearray(header)
    for name, data, start, end, fine, volume, bits in samples:
        body.extend(pack('<22sIIIbBB', name.encode('ascii'), len(data), start, end, fine, volume, bits == 16))
    body.extend(bytes(orders).ljust(128, b'\0'))
    for events in tracks:
        track = bytearray(ROWS * 3)
        for row, (note, sample, effect, param) in events.items():
            track[row * 3:row * 3 + 3] = bytes((note << 2 | sample >> 4, (sample & 15) << 4 | effect, param))
        body.extend(track)
    for pattern in patterns:
        body.extend(pack('<32H', *pattern, *([0] * (32 - len(pattern)))))
    for _, data, _, _, _, _, _ in samples:
        body.extend(data)
    return body


def sample_bank():
    tone = bytes(round(128 + 96 * sin(2 * pi * i / 64)) for i in range(1024))
    bass = b''.join(pack('<H', round(32768 + 24000 * cos(2 * pi * i / 64))) for i in range(256))
    drum = bytes(round(128 + 104 * sin(2 * pi * (i / 65 + 1.8 * (1 - 1 / (1 + i / 120)))) * (1 - i / 512))
                 for i in range(512))
    return [('Sine', tone, 0, len(tone), 0, 60, 8),
            ('Bass', bass, 8, len(bass) - 8, -3, 48, 16),
            ('Kick', drum, 0, 0, 0, 58, 8)]


def timing(samples):
    tracks = [
        {0: (24, 1, 15, 6), 8: (36, 1, 15, 125), 16: (24, 1, 15, 3), 24: (36, 1, 15, 150),
         32: (24, 1, 15, 3), 40: (36, 1, 15, 150), 48: (0, 0, 12, 0)},
        {32: (0, 0, 15, 150), 40: (0, 0, 15, 3)},
    ]
    return mtm('Timing probes', samples[:1], tracks, [(1, 2)], [0], pans=(0, 15, 7, 7))


def clock_sweep(samples):
    tracks = [
        {row: (24 + 12 * (row % 2), 1, 15, ((pattern * 64 + row) % 255) + 1)
         for row in range(64)}
        for pattern in range(4)
    ]
    return mtm('Clock sweep', samples[:1], tracks, [(i+1,) for i in range(4)],
               [0, 1, 2, 3], pans=(0, 15, 7, 7))


def volume_sweep(samples):
    tracks = [
        {row: (24 + 12 * (row % 2), 1, 12, row) for row in range(64)},
        {0: (24, 1, 12, 64)},
    ]
    return mtm('Volume sweep', samples[:1], tracks, [(1,), (2,)], [0, 1],
               pans=(0, 15, 7, 7))


def layout(samples, invalid=False):
    offsets = {0: (24, 1, 9, 1), 4: (24, 2, 9, 1), 8: (36, 2, 9, 0), 12: (0, 0, 14, 0xc2)}
    pulse = {0: (30, 3, 0, 0), 8: (30, 3, 14, 0x93)}
    patterns = [(3 if invalid else 1, 1, 2), (2, 0, 1)]
    return mtm('Reuse and offsets', samples, [offsets, pulse], patterns, [0, 1], pans=(0, 15, 7, 9))


def melody(samples):
    # Frere Jacques, a traditional round. Each figure occupies 16 rows.
    phrases = (
        ((0, 0), (3, 2), (6, 4), (9, 0)),
        ((0, 4), (3, 5), (6, 7)),
        ((0, 7), (2, 9), (4, 7), (6, 5), (8, 4), (11, 0)),
        ((0, 0), (3, -5), (6, 0)),
    )
    tracks = [{row: (36 + key, 1, 0, 0) for row, key in phrase} for phrase in phrases]
    tracks.append({0: (24, 3, 15, 0x88), 3: (24, 3, 0, 0), 6: (24, 3, 14, 0x93), 9: (24, 3, 0, 0)})
    tracks.append({
        0: (24, 2, 0, 0x37), 1: (0, 0, 1, 3), 2: (0, 0, 2, 3),
        3: (29, 2, 3, 4), 4: (0, 0, 5, 1), 5: (0, 0, 4, 0x43),
        6: (0, 0, 6, 1), 7: (0, 0, 7, 0x42), 8: (24, 2, 9, 1),
        9: (0, 0, 10, 1), 10: (0, 0, 12, 32), 11: (0, 0, 14, 0x8f),
        12: (24, 2, 14, 0xd2), 13: (0, 0, 14, 0xc3), 14: (0, 0, 14, 0xe2),
    })
    tracks.append({0: (24, 1, 14, 0x51), 1: (0, 0, 14, 0x11), 2: (0, 0, 14, 0x21),
                   4: (0, 0, 14, 0xa2), 5: (0, 0, 14, 0xb2), 6: (0, 0, 12, 0), 15: (0, 0, 13, 0)})
    tracks.append({15: (0, 0, 11, 8)})
    patterns = [(i + 1, 6, 5, 7) for i in range(3)] + [(4, 6, 5, 8)]
    # A pattern break on row 15 keeps each phrase short even on a 64-row editor.
    return mtm('Frere Jacques', samples, tracks, patterns, [0, 0, 1, 1, 2, 2, 3, 3])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output', type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    samples = sample_bank()
    fixtures = {
        'timing.mtm': timing(samples),
        'clock-sweep.mtm': clock_sweep(samples),
        'volume-sweep.mtm': volume_sweep(samples),
        'reuse-offset-loops.mtm': layout(samples),
        'bad-track-reference.mtm': layout(samples, invalid=True),
        'frere-jacques.mtm': melody(samples),
    }
    fixtures['short-sample.mtm'] = fixtures['reuse-offset-loops.mtm'][:-1]
    for name, data in fixtures.items():
        (args.output / name).write_bytes(data)


if __name__ == '__main__':
    main()
