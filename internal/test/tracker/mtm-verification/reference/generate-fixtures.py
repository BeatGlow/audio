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


def pan_sweep():
    samples = [('Pan sweep tone', bytes([160]) * 512, 0, 512, 0, 60, 8)]
    track = {
        **{pan: (0, 0, 14, 0x80 | pan) for pan in range(16)},
        16: (0, 0, 12, 32),
        **{17 + pan: (0, 0, 14, 0x80 | pan) for pan in range(16)},
        33: (0, 0, 12, 0),
    }
    track[0] = (24, 1, 14, 0x80)
    return mtm('GF1 pan sweep', samples, [track], [(1,)], [0], pans=(0,))


def pitch_sweep(finetunes, title='GF1 pitch sweep'):
    tone = bytes(round(128 + 100 * sin(i * 2 * pi / 64)) for i in range(512))
    samples = [(str(tune), tone, 0, len(tone), tune, 32, 8) for tune in finetunes]
    refs = tuple(range(1, len(samples) + 1))
    tracks = [{note - 1: (note, instrument, 0, 0) for note in range(1, ROWS)}
              for instrument in refs]
    return mtm(title, samples, tracks, [refs], [0], pans=(7,) * len(refs))


def pitch_effects():
    tone = bytes(round(128 + 100 * sin(i * 2 * pi / 64)) for i in range(1024))
    commands = (
        ((0, 0), (1, 1), (1, 8), (2, 8), (2, 1)),
        ((0, 0), (14, 0x11), (14, 0x12), (14, 0x21), (14, 0x22)),
        ((0, 0), (0, 0x12), (0, 0xf1), (0, 0x27)),
        ((0, 0), (4, 0x31), (4, 0x33), (4, 0x37)),
        ((0, 0), (14, 0x57), (14, 0x5f), (0, 0), (14, 0x50)),
        ((0, 0), (3, 0x07), (3, 0), (3, 0), (3, 0)),
        ((0, 0), (1, 1), (1, 8), (2, 8), (2, 1)),
    )
    tracks = []
    for channel, line in enumerate(commands):
        track = {row: (0, 0, effect, param) for row, (effect, param) in enumerate(line)}
        track[0] = (60 if channel == 6 else 38, 1, 0, 0)
        if channel == 4:
            for row, (effect, param) in enumerate(line[1:], 1):
                track[row] = (38, 0, effect, param)
        if channel == 5:
            track[1] = (42, 0, 3, 7)
        tracks.append(track)
    refs = tuple(range(1, len(tracks) + 1))
    return mtm('GF1 pitch effects', [('Sine', tone, 0, len(tone), 0, 32, 8)],
               tracks, [refs], [0], pans=(7,) * len(refs))


def sample_conversion(title, bits, levels):
    sample_format = '<H' if bits == 16 else 'B'
    samples = [(str(value), pack(sample_format, value) * 1024,
                0, 1024 * (bits // 8), 0, 60, bits) for value in levels]
    track = {i * 7: (24, i + 1, 0, 0) for i in range(len(samples))}
    return mtm(title, samples, [track], [(1,)], [0], pans=(0, 0, 0, 0))


def finetune_memory(samples):
    notes = {row: (24, 1, 0, 0) for row in range(18)}
    tune = {1: (24, 1, 14, 0x5f), 3: (24, 0, 14, 0x54), 5: (0, 1, 14, 0x55),
            7: (0, 0, 14, 0x56), 9: (24, 1, 14, 0x58), 11: (24, 1, 14, 0x50),
            13: (24, 0, 14, 0x57)}
    return mtm('Finetune memory', samples, [notes, tune, notes], [(1, 2, 3)], [0], pans=(0, 7, 15))


def instrument_memory(samples):
    lead = {0: (24, 1, 0, 0), 2: (0, 2, 0, 0), 4: (36, 1, 14, 0xd2),
            6: (48, 0, 14, 0xd2), 8: (0, 2, 14, 0xd2), 10: (0, 1, 9, 1)}
    bass = {0: (24, 1, 0, 0), 2: (0, 2, 14, 0x55), 4: (0, 1, 0, 0),
            6: (0, 2, 12, 0), 8: (0, 1, 3, 4), 10: (24, 0, 14, 0x50)}
    return mtm('Instrument memory', samples, [lead, bass], [(1, 2)], [0], pans=(0, 15))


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


def short_patterns(samples):
    tracks = [{0: (note, 1, 0, 0), 7: (note + 4, 1, 0, 0),
               8: (note + 7, 1, 0, 0), 10: (note + 12, 1, 0, 0)}
              for note in (24, 36)]
    return mtm('Short pattern probe', samples[:1], tracks, [(1,), (2,)], [0, 1], rows=8)


def adjacent_sample(polarity, next_value):
    samples = [('One shot', bytes([145]) * 256, 0, 0, 0, 60, 8),
               ('Unused next sample', bytes([next_value]) * 256, 0, 0, 0, 60, 8)]
    track = {0: (24, 1, 0, 0), 4: (24, 1, 0, 0)}
    return mtm(f'Adjacent {polarity}', samples, [track], [(1,)], [0], pans=(0, 0, 0, 0))


def modulation_memory(samples):
    tone = samples[0]
    sample = (*tone[:5], 32, tone[6])
    tracks = [
        {0: (48, 1, 4, 0xa3), 1: (0, 0, 4, 0xa3), 4: (0, 0, 4, 0xa3),
         5: (48, 1, 4, 0xa3), 7: (48, 1, 0, 0), 8: (0, 0, 4, 0xa3),
         9: (0, 0, 4, 0x80), 10: (0, 0, 6, 0), 12: (0, 0, 4, 0), 14: (0, 0, 4, 0xa3)},
        {0: (48, 1, 0, 0), 1: (0, 0, 4, 0xa3), 2: (0, 0, 4, 0xa3),
         3: (48, 1, 0, 0), 4: (0, 0, 4, 0xa2), 5: (0, 0, 4, 0xa3),
         6: (48, 1, 4, 0xa3), 8: (0, 0, 4, 0xa3)},
        {0: (36, 1, 7, 0xa3), 1: (0, 0, 7, 0xa3), 3: (0, 0, 7, 0xa3),
         4: (0, 0, 7, 0xaf), 6: (36, 1, 7, 0xaf)},
        {0: (42, 1, 0, 0), **{row: (0, 0, 2, 15) for row in range(1, 14)},
         **{row: (0, 0, 1, 15) for row in range(15, 26)}},
        {0: (36, 1, 7, 0xa3), 1: (36, 1, 7, 0xa3), 2: (36, 0, 0, 0),
         3: (0, 0, 7, 0xa3), 4: (36, 0, 7, 0xa3)},
        {0: (48, 1, 4, 0xa3), 1: (49, 1, 3, 4), 2: (0, 0, 4, 0xa3)},
        {0: (48, 1, 4, 0xa3), 1: (48, 1, 0, 0), 4: (0, 0, 4, 0xa3)},
    ]
    refs = tuple(range(1, len(tracks) + 1))
    return mtm('Modulation memory', [sample], tracks, [refs], [0], pans=(2, 13, 6, 9, 3, 12, 7))


def low_pitch_slide(samples):
    alternating = {
        0: (46, 1, 12, 48),
        **{row: (0, 0, 2, 15) for row in range(1, 6)},
        **{row: (0, 0, 2, 15) if row % 2 else (0, 0, 5, 2) for row in range(6, 18)},
        18: (0, 0, 12, 0),
    }
    sustained = {
        0: (46, 1, 12, 48),
        **{row: (0, 0, 2, 15) for row in range(1, 30)},
        30: (0, 0, 12, 0),
    }
    lower = {
        0: (21, 1, 12, 48),
        **{row: (0, 0, 2, 15) for row in range(1, 35)},
        35: (0, 0, 12, 0),
    }
    return mtm('Low pitch slide', samples[:1], [alternating, sustained, lower],
               [(1, 2, 3)], [0], pans=(0, 7, 15))


def portamento_memory(samples):
    target = [
        {0: (36, 1, 0, 0), 1: (0, 0, 3, 4), 2: (0, 1, 3, 4), 4: (0, 0, 3, 0)},
        {0: (36, 1, 0, 0), 1: (48, 0, 3, 1), 2: (0, 0, 3, 0), 3: (0, 1, 3, 0)},
        {0: (36, 1, 3, 4), 1: (0, 0, 3, 0), 4: (36, 1, 0, 0), 5: (0, 1, 3, 4)},
    ]
    command = [
        {0: (36, 1, 0, 0), 1: (48, 2, 5, 1), 2: (0, 0, 3, 4), 4: (36, 0, 0, 0), 5: (0, 0, 3, 0)},
        {0: (36, 1, 5, 1), 1: (48, 1, 0, 0), 2: (36, 2, 3, 4), 4: (36, 1, 0, 0), 5: (0, 0, 3, 4)},
        {0: (36, 1, 0, 0), 1: (48, 2, 3, 4), 2: (36, 1, 0, 0), 3: (0, 0, 3, 0), 4: (36, 0, 0, 0), 5: (0, 0, 5, 1)},
    ]
    return {
        'porta-target-memory.mtm': mtm('No-note portamento', samples[:1], target, [(1, 2, 3)], [0], pans=(0, 7, 15)),
        'porta-command-memory.mtm': mtm('Portamento commands', samples[:2], command, [(1, 2, 3)], [0], pans=(0, 7, 15)),
    }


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
        'pan-sweep.mtm': pan_sweep(),
        'pitch-effects.mtm': pitch_effects(),
        'low-slide.mtm': low_pitch_slide(samples),
        'pitch-signed.mtm': pitch_sweep(range(-8, 8)),
        'pitch-sweep.mtm': pitch_sweep((*range(8, 16), *range(8))),
        'finetune-memory.mtm': finetune_memory(samples),
        'instrument-memory.mtm': instrument_memory(samples),
        'sample-polarity.mtm': sample_conversion('GF1 sample polarity', 8,
                                                 (0, 32, 64, 96, 128, 160, 192, 224, 255)),
        'polarity-16bit.mtm': sample_conversion('GF1 16-bit samples', 16,
                                                 (0x0031, 0x2077, 0x7fff, 0x8000,
                                                  0x80ff, 0x9fff, 0xe000, 0xffff)),
        'reuse-offset-loops.mtm': layout(samples),
        'bad-track-reference.mtm': layout(samples, invalid=True),
        'frere-jacques.mtm': melody(samples),
        'short-patterns.mtm': short_patterns(samples),
        'adjacent-positive.mtm': adjacent_sample('positive', 232),
        'adjacent-negative.mtm': adjacent_sample('negative', 24),
        'modulation-memory.mtm': modulation_memory(samples),
    }
    fixtures.update(portamento_memory(samples))
    fixtures['short-sample.mtm'] = fixtures['reuse-offset-loops.mtm'][:-1]
    for name, data in fixtures.items():
        (args.output / name).write_bytes(data)


if __name__ == '__main__':
    main()
