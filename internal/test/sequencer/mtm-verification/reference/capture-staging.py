#!/usr/bin/env python3
"""Drive the original MultiTracker editor in a pinned DOSBox Staging build."""

from array import array
import argparse
from concurrent.futures import ThreadPoolExecutor
import csv
import itertools
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import sys
import time
import urllib.error
import urllib.request
import wave

RATE_CHOICES = (44100, 48000)
EDITOR_TITLE = 'MultiTracker Module Editor'
POSITION = re.compile(r'Playing Ordr:(\d+).*?Playing Note:(\d+)', re.S)
CONFIG = """
[sdl]
output=texture
pause_when_inactive=off
[dosbox]
machine=svga_s3
memsize=16
[cpu]
core=normal
cpu_cycles=12000
[mixer]
nosound=off
rate={rate}
compressor=off
reverb=off
chorus=off
[gus]
gus=on
gusbase=240
gusirq=7
gusdma=3
gus_filter=off
[sblaster]
sbtype=none
[webserver]
webserver_enabled=on
webserver_port={port}
"""


class Guest:
    def __init__(self, port):
        self.base = f'http://127.0.0.1:{port}/api/v1/memory/'

    def read(self, address, size):
        url = f'{self.base}{address:#x}/{size}'
        for attempt in range(5):
            try:
                with urllib.request.urlopen(url, timeout=2) as response:
                    return response.read()
            except urllib.error.HTTPError as error:
                if error.code != 500:
                    raise
                if attempt == 4:
                    detail = error.read(512).decode('utf-8', errors='replace')
                    raise RuntimeError(f'guest memory read failed: {detail}') from error
                error.close()
                time.sleep(.025)

    def write(self, address, data):
        request = urllib.request.Request(
            self.base + hex(address), data, method='PUT',
            headers={'Content-Type': 'application/octet-stream'},
        )
        with urllib.request.urlopen(request, timeout=2):
            pass

    def key(self, code):
        head, tail = struct.unpack('<HH', self.read(0x41a, 4))
        next_tail = 0x1e + (tail - 0x1e + 2) % 32
        if not 0x1e <= tail < 0x3e or next_tail == head:
            raise RuntimeError('guest keyboard buffer is invalid or full')
        self.write(0x400 + tail, struct.pack('<H', code))
        self.write(0x41c, struct.pack('<H', next_tail))

    def screen(self, start=0, rows=25):
        data = self.read(0xb8000 + 160 * start, 160 * rows)
        return data[::2].decode('cp437')

    def wait(self, predicate, seconds=10):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            try:
                observed = self.screen()
            except (OSError, urllib.error.URLError):
                time.sleep(.1)
                continue
            if predicate(observed):
                return observed
            time.sleep(.03)
        raise RuntimeError('guest did not reach the expected screen')

    def load_song(self, title):
        self.wait(lambda screen: EDITOR_TITLE in screen)
        self.key(0x8500)  # F11
        self.wait(lambda screen: 'SONG.MTM' in screen)
        # Staging's mounted-directory listing is in DOS filename order.
        for _ in range(2):
            self.key(0x4d00)  # Right
            time.sleep(.06)
        self.key(0x1c0d)  # Enter
        if self.wait(lambda screen: title == screen[211:231].strip() or 'Error while loading' in screen)[211:231].strip() != title:
            raise RuntimeError(f'editor rejected {title!r}')

    def trace(self, audio, output, limit, frame_bytes, follow_wrap):
        self.key(0x3f00)  # F5
        start = time.monotonic()
        seen = set()
        prior = candidate = None
        with output.open('w', newline='') as log:
            rows = csv.writer(log)
            rows.writerow(('seconds', 'written_frames', 'order', 'row'))
            while time.monotonic() - start < limit:
                match = POSITION.search(self.screen(10, 2))
                if match:
                    position = tuple(map(int, match.groups()))
                    if position == candidate and position != prior:
                        frames = audio.stat().st_size // frame_bytes
                        rows.writerow((time.monotonic() - start, frames, *position))
                        log.flush()
                        if position in seen:
                            if follow_wrap:
                                # The editor display leads the last held note.
                                # Capture through the next reported position.
                                deadline = time.monotonic() + 30
                                while time.monotonic() < deadline:
                                    following = POSITION.search(self.screen(10, 2))
                                    if following and tuple(map(int, following.groups())) != position:
                                        boundary = audio.stat().st_size // frame_bytes
                                        output.with_suffix('.boundary').write_text(f'{boundary}\n')
                                        break
                                    time.sleep(.009)
                                else:
                                    raise RuntimeError('editor stayed on the repeated row')
                            self.key(0x4200)  # F8
                            return
                        seen.add(position)
                        prior = position
                    candidate = position
                time.sleep(.007)
        self.key(0x4200)
        raise RuntimeError(f'no repeated position after {limit:g} seconds')


def write_wave(raw, output, rate, pcm16):
    with wave.open(str(output), 'wb') as wav, raw.open('rb') as source:
        wav.setparams((2, 2, rate, 0, 'NONE', 'not compressed'))
        while data := source.read(65536):
            if pcm16:
                wav.writeframesraw(data)
                continue
            floats = array('f', data)
            pcm = array('h', (max(-32768, min(32767, round(value * 32768))) for value in floats))
            wav.writeframesraw(pcm.tobytes())


def capture(args, module, rate, take, port):
    output = args.output.resolve() / f'{module.stem}-{rate}-take{take}'
    dos = output / 'dos'
    dos.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(args.editor, dos / 'MMEDIT.EXE')
    shutil.copyfile(args.config, dos / 'MMEDIT.CFG')
    shutil.copyfile(module, dos / 'SONG.MTM')
    title = module.read_bytes()[4:24].split(b'\0')[0].decode('cp437').strip()
    conf = output / 'staging.conf'
    conf.write_text(CONFIG.format(rate=rate, port=port))
    raw = output / ('capture.s16le' if args.instrumented else 'capture.f32le')
    env = dict(os.environ, SDL_VIDEODRIVER='dummy', SDL_AUDIODRIVER='disk',
               SDL_DISKAUDIOFILE=str(raw), XDG_CONFIG_HOME=str(output / 'config'))
    if args.instrumented:
        env.update(SDL_AUDIODRIVER='dummy', MTM_CAPTURE_RAW=str(raw))
        if args.gf1:
            env['MTM_CAPTURE_GF1'] = str(output / 'chip-19293.s16le')
            env['MTM_CAPTURE_GF1_SYNC'] = str(output / 'chip-clock-19293.s16le')
        if args.clocked_gf1:
            env['MTM_CAPTURE_EXACT_GF1'] = str(output / 'chip-exact-19293.s16le')
        if args.per_frame_stop:
            env['MTM_DIAGNOSTIC_PER_SAMPLE_STOP'] = '1'
        if args.gf1_pan_law:
            env['MTM_GF1_PAN_OFFSETS'] = '1'
        if args.mask_frequency_bit:
            env['MTM_GF1_MASK_FREQ_BIT'] = '1'
        if args.fractional_gf1_clock:
            env['MTM_GF1_FRACTIONAL_CLOCK'] = '1'
        if args.trace_position:
            env['MTM_TRACE_POSITION'] = '1'
        if args.trace_io or args.clocked_gf1:
            env['MTM_TRACE_IO'] = '1'
    command = [
        str(args.dosbox.resolve()), '--noprimaryconf', '--nolocalconf', '--conf', str(conf),
        '-c', f'mount c "{dos}"', '-c', 'c:', '-c', 'MMEDIT',
    ]
    with (output / 'staging.log').open('w') as log, subprocess.Popen(
        command, cwd=output, env=env, stdout=log, stderr=log,
    ) as process:
        try:
            guest = Guest(port)
            guest.load_song(title)
            guest.trace(raw, output / 'rows.csv', args.limit, 4 if args.instrumented else 8, args.follow_wrap)
        finally:
            process.terminate()
            process.wait(timeout=10)
    if args.clocked_gf1:
        wave_rate = 19294 if args.fractional_gf1_clock else 19293
        write_wave(output / 'chip-exact-19293.s16le', output / 'chip-exact.wav', wave_rate, True)
    else:
        write_wave(raw, output / 'capture.wav', rate, args.instrumented)
    print(f'{module.name} at {rate} Hz, take {take}: {output.name}', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dosbox', type=Path, required=True)
    parser.add_argument('--editor', type=Path, required=True)
    parser.add_argument('--config', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--port', type=int, default=18190)
    parser.add_argument('--jobs', type=int, default=1)
    parser.add_argument('--limit', type=float, default=600)
    parser.add_argument('--instrumented', action='store_true')
    parser.add_argument('--trace-io', action='store_true')
    parser.add_argument('--trace-position', action='store_true',
                        help='log display positions using the emulated clock')
    chip = parser.add_mutually_exclusive_group()
    chip.add_argument('--gf1', action='store_true')
    chip.add_argument('--clocked-gf1', action='store_true')
    parser.add_argument('--per-frame-stop', action='store_true',
                        help='check stopped voices on every GF1 chip frame')
    parser.add_argument('--gf1-pan-law', action='store_true',
                        help='apply the GF1-compatible hardware pan offsets before volume conversion')
    parser.add_argument('--mask-frequency-bit', action='store_true')
    parser.add_argument('--fractional-gf1-clock', action='store_true')
    parser.add_argument('--follow-wrap', action='store_true')
    parser.add_argument('--takes', type=int, default=1)
    parser.add_argument('modules', type=Path, nargs='+')
    args = parser.parse_args()
    if args.clocked_gf1 and not args.instrumented:
        parser.error('--clocked-gf1 requires --instrumented')
    if args.trace_position and not args.instrumented:
        parser.error('--trace-position requires --instrumented')
    if args.per_frame_stop and not args.clocked_gf1:
        parser.error('--per-frame-stop requires --clocked-gf1')
    if args.gf1_pan_law and not args.clocked_gf1:
        parser.error('--gf1-pan-law requires --clocked-gf1')
    if args.mask_frequency_bit and not args.clocked_gf1:
        parser.error('--mask-frequency-bit requires --clocked-gf1')
    if args.fractional_gf1_clock and not args.clocked_gf1:
        parser.error('--fractional-gf1-clock requires --clocked-gf1')
    tasks = list(itertools.product(args.modules, RATE_CHOICES, range(1, args.takes + 1)))
    failed = False
    with ThreadPoolExecutor(max_workers=args.jobs) as workers:
        jobs = [(task, workers.submit(capture, args, *task, args.port + i)) for i, task in enumerate(tasks)]
        for task, job in jobs:
            try:
                job.result()
            except (OSError, RuntimeError, subprocess.SubprocessError) as error:
                print(f'{task}: {error}', file=sys.stderr, flush=True)
                failed = True
    return int(failed)


if __name__ == '__main__':
    sys.exit(main())
