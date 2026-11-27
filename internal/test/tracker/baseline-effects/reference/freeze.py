#!/usr/bin/env python3
"""Freeze offline trace and PCM excerpts from independently rendered files."""

import argparse
import gzip
from pathlib import Path


def freeze(capture, folder):
    folder.mkdir(exist_ok=True)
    for profile in ("mod", "xm", "s3m", "it"):
        stem = "pt2" if profile == "mod" else profile
        for rate in (44100, 48000):
            trace = (capture / f"{stem}-{rate}.csv").read_bytes()
            target = folder / f"{profile}-{rate}.csv.gz"
            with target.open("wb") as output:
                with gzip.GzipFile(filename="", mode="wb", fileobj=output, mtime=0) as compressed:
                    compressed.write(trace)
        start = {"mod": 17, "xm": 0, "s3m": 0, "it": 1208640}[profile]
        data = (capture / f"{stem}-48000.raw").read_bytes()
        pcm = data[4 * start:4 * (start + 12000)]
        if len(pcm) != 48000:
            raise ValueError(f"{profile} PCM excerpt is truncated")
        (folder / f"{profile}-48000.s16le").write_bytes(pcm)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("capture", type=Path)
    args = parser.parse_args()
    freeze(args.capture, Path(__file__).parent / "testdata")
