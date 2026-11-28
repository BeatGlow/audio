#!/usr/bin/env python3
"""Align stereo captures by the first audible source sample."""

from array import array
import argparse
import csv
from fractions import Fraction
from pathlib import Path
import subprocess
import sys
import tempfile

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


def align(directory, go_dir, output, clocked_gf1):
    stem, rate, take = directory.name.rsplit('-', 2)
    if take != 'take1':
        return
    basename = f'{stem}.mtm-{rate}'
    beatglow = go_dir / (basename + '.raw')
    rows = list(csv.DictReader((directory / 'rows.csv').open()))
    if len(rows) < 2:
        raise ValueError(f'incomplete position trace for {directory.name}')
    last = rows[-1]
    if not any((x['order'], x['row']) == (last['order'], last['row']) for x in rows[:-1]):
        raise ValueError(f'no observed first-pass boundary for {directory.name}')
    boundary = directory / 'rows.boundary'
    first_pass_end = int(boundary.read_text()) if boundary.exists() else int(last['written_frames'])
    if clocked_gf1:
        # Capture stops at the repeated position. The SDL frames contain
        # placeholders and provide no endpoint for this stream.
        with tempfile.NamedTemporaryFile(dir=output) as resampled:
            with (directory / 'staging.log').open() as log:
                clock = next((line.split()[2] for line in log if line.startswith('GF1EXACT ')), None)
            if clock is None:
                raise ValueError(f'no clock metadata in {directory}')
            chip_rate = Fraction(clock)
            # Scale both rates by the denominator so FFmpeg gets the
            # exact ratio even though it takes integer sample rates.
            convert = f'aresample={int(rate) * chip_rate.denominator},asetrate={rate}'
            subprocess.run(['ffmpeg', '-nostdin', '-loglevel', 'error', '-y',
                            '-f', 's16le', '-ar', str(chip_rate.numerator), '-ac', '2',
                            '-i', str(directory / 'chip-exact-19293.s16le'),
                            '-af', convert, '-ar', rate, '-f', 's16le', resampled.name], check=True)
            native_onset, go_onset, offset, frames = copy_aligned(
                Path(resampled.name), beatglow, output / (basename + '.raw'),
                Path(resampled.name).stat().st_size // 4)
    else:
        native_onset, go_onset, offset, frames = copy_aligned(
            directory / 'capture.s16le', beatglow, output / (basename + '.raw'), first_pass_end)
    with (output / (basename + '.csv')).open('w', newline='') as file:
        writer = csv.writer(file)
        writer.writerow(('frame', 'order', 'pattern', 'row', 'speed', 'tempo'))
        for row in rows[:-1]:
            elapsed = float(row['seconds']) - float(rows[0]['seconds'])
            frame = max(0, round(elapsed * int(rate)))
            writer.writerow((frame, row['order'], '', row['row'], '', ''))
    print(f'{basename}: native onset {native_onset}, Go onset {go_onset}, trim {offset}, '
          f'{frames} frames, {len(rows)-1} observed rows', flush=True)


def copy_aligned(native, beatglow, target, first_pass_end):
    native_onset, go_onset = onset(native), onset(beatglow)
    offset = native_onset - go_onset
    end = min(first_pass_end, native.stat().st_size // 4)
    if offset < 0 or end <= offset:
        raise ValueError(f'invalid first-pass bounds in {native}: {offset} to {end}')
    with native.open('rb') as reference, target.open('wb') as aligned:
        reference.seek(4 * offset)
        remaining = 4 * (end - offset)
        while remaining:
            block = reference.read(min(remaining, 65536))
            if not block:
                raise EOFError(native)
            aligned.write(block)
            remaining -= len(block)
    return native_onset, go_onset, offset, end - offset


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--go-pcm', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--clocked-gf1', action='store_true')
    parser.add_argument('captures', type=Path, nargs='+')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for directory in args.captures:
        align(directory, args.go_pcm, args.output, args.clocked_gf1)


if __name__ == '__main__':
    main()
