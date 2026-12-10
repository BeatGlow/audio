"""Render the pinned S3M chart and fixture references at both test rates."""

import argparse
import hashlib
import json
from pathlib import Path
import subprocess
from concurrent.futures import ThreadPoolExecutor


def captures(args):
    manifests = Path(__file__).resolve().parent.parent
    chart = json.loads((manifests / "corpus.json").read_text())
    suite = json.loads((manifests / "suite.json").read_text())
    inputs = [
        (row["archive_id"], args.corpus / f"{row['archive_id']}.s3m", row["sha256"], 600)
        for row in chart
    ]
    inputs += [
        (1000 + row["fixture_id"], args.fixtures / row["filename"], row["sha256"], 45)
        for row in suite
    ]
    for ident, source, digest, seconds in inputs:
        if hashlib.sha256(source.read_bytes()).hexdigest() != digest:
            raise ValueError(f"{source} does not match its pinned SHA-256")
        for rate in (44100, 48000):
            for card in ("sbpro", "gus", "openmpt"):
                folder = args.output / card
                folder.mkdir(parents=True, exist_ok=True)
                stem = folder / f"{ident}-{rate}"
                if card == "openmpt":
                    command = [args.openmpt.resolve(), str(rate), str(seconds), "linear", "0"]
                else:
                    command = [args.st3play.resolve(), str(rate), str(seconds), card]
                yield command + [source, stem.with_suffix(".csv"), stem.with_suffix(".raw")], stem


def render(item):
    command, stem = item
    with stem.with_suffix(".log").open("wb") as log:
        subprocess.run(command, stdout=log, stderr=log, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--corpus", required=True, type=Path)
    parser.add_argument("--fixtures", required=True, type=Path)
    parser.add_argument("--st3play", required=True, type=Path)
    parser.add_argument("--openmpt", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    runs = list(captures(args))
    with ThreadPoolExecutor(max_workers=4) as executor:
        list(executor.map(render, runs))
    print(f"{len(runs)} captures in {args.output}")


if __name__ == "__main__":
    main()
