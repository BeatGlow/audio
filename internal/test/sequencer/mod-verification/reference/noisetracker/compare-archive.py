"""Compare a complete PAL NoiseTracker trace to the original 68000 player."""

import argparse
import csv
import re
from pathlib import Path


def read_trace(path):
    with path.open(newline="") as stream:
        return list(csv.DictReader(stream))


def compare(original, beatglow, rate, restart, summary):
    lead_in = 5
    register_names = [
        f"{register}{channel}"
        for channel in range(4)
        for register in ("period", "volume")
    ]
    compared_fields = ["subtick", "speed", *register_names]
    if not beatglow or len(original) <= lead_in + len(beatglow):
        raise ValueError("capture must include the first tick after BeatGlow EOF")

    row = None
    visited = set()
    for tick, got in enumerate(beatglow):
        source_tick = tick + lead_in
        want = original[source_tick]
        if want["subtick"] == "0":
            previous = original[source_tick - 1]
            row = (previous["nextorder"], previous["nextrow"])
        if (got["order"], got["row"]) != row:
            raise ValueError(f"tick {tick}: row {got['order']}/{got['row']}, expected {row}")
        visited.add(row)
        frame = tick * rate * 313 * 227 // 3546895
        if int(got["frame"]) != frame:
            raise ValueError(f"tick {tick}: frame {got['frame']}, expected {frame}")
        for field in compared_fields:
            if got[field] != want[field]:
                raise ValueError(f"tick {tick}: {field} {got[field]}, expected {want[field]}")

    last = original[lead_in + len(beatglow) - 1]
    next_tick = original[lead_in + len(beatglow)]
    destination = (last["nextorder"], last["nextrow"])
    if next_tick["subtick"] != "0" or destination != (str(restart), "0") or destination not in visited:
        raise ValueError(f"capture ends before the expected restart at order {restart}, row 0")
    frames = len(beatglow) * rate * 313 * 227 // 3546895
    counts = re.fullmatch(r"EOF (\d+) frames, (\d+) ticks, PCM SHA-256 [0-9a-f]{64}", summary.strip())
    if not counts or tuple(map(int, counts.groups())) != (frames, len(beatglow)):
        raise ValueError(f"BeatGlow summary does not match EOF at {frames} frames")
    print(f"{len(beatglow)} matching musical ticks, EOF at {frames} frames, restart at order {restart}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("original", type=Path)
    parser.add_argument("beatglow", type=Path)
    parser.add_argument("summary", type=Path)
    parser.add_argument("rate", type=int, choices=(44100, 48000))
    parser.add_argument("restart", type=int)
    args = parser.parse_args()
    compare(read_trace(args.original), read_trace(args.beatglow), args.rate, args.restart, args.summary.read_text())


if __name__ == "__main__":
    main()
