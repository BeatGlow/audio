#!/usr/bin/env python3
"""Align pre-SDL stereo captures by the first audible source sample."""

from array import array
import argparse
import csv
from pathlib import Path
import sys

THRESHOLD = 64  # About -54 dBFS in signed 16-bit PCM.


def onset(path):
    with path.open('rb') as source:
        frame = 0
        while block := source.read(65536):
            samples = array('h', block)
            if sys.byteorder != 'little':
                samples.byteswap()
            for i, value in enumerate(samples):
                if abs(value) >= THRESHOLD:
                    return frame + i // 2
            frame += len(samples) // 2
    raise ValueError(f'no audible samples in {path}')


def align(directory, go_dir, output):
    stem, rate, take = directory.name.rsplit('-', 2)
    if take != 'take1':
        return
    basename = f'{stem}.mtm-{rate}'
    beatglow = go_dir / (basename + '.raw')
    native = directory / 'capture.s16le'
    rows = list(csv.DictReader((directory / 'rows.csv').open()))
    if len(rows) < 2:
        raise ValueError(f'incomplete position trace for {directory.name}')
    last = rows[-1]
    if not any((x['order'], x['row']) == (last['order'], last['row']) for x in rows[:-1]):
        raise ValueError(f'no observed first-pass boundary for {directory.name}')
    native_onset, go_onset = onset(native), onset(beatglow)
    offset = native_onset - go_onset
    if offset < 0:
        raise ValueError(f'negative onset alignment for {directory.name}: {offset}')
    boundary = directory / 'rows.boundary'
    first_pass_end = int(boundary.read_text()) if boundary.exists() else int(last['written_frames'])
    end = min(first_pass_end, native.stat().st_size // 4)
    with native.open('rb') as reference, (output / (basename + '.raw')).open('wb') as aligned:
        reference.seek(4 * offset)
        remaining = 4 * (end - offset)
        if remaining <= 0:
            raise ValueError(f'empty first pass for {directory.name}')
        while remaining:
            block = reference.read(min(remaining, 65536))
            if not block:
                raise EOFError(native)
            aligned.write(block)
            remaining -= len(block)
    with (output / (basename + '.csv')).open('w', newline='') as file:
        writer = csv.writer(file)
        writer.writerow(('frame', 'order', 'pattern', 'row', 'speed', 'tempo'))
        for row in rows[:-1]:
            elapsed = float(row['seconds']) - float(rows[0]['seconds'])
            frame = max(0, round(elapsed * int(rate)))
            writer.writerow((frame, row['order'], '', row['row'], '', ''))
    print(f'{basename}: native onset {native_onset}, Go onset {go_onset}, trim {offset}, '
          f'{end-offset} frames, {len(rows)-1} observed rows', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--go-pcm', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('captures', type=Path, nargs='+')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for directory in args.captures:
        align(directory, args.go_pcm, args.output)


if __name__ == '__main__':
    main()
