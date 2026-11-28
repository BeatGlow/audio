"""Render the pinned STM chart and fixture references at both test rates."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
import json
from pathlib import Path
import subprocess


def captures(args):
    manifests = Path(__file__).resolve().parent.parent
    chart = json.loads((manifests / "corpus.json").read_text())
    suite = json.loads((manifests / "suite.json").read_text())
    inputs = [
        (row["archive_id"], args.corpus / f"{row['archive_id']}.stm", row["sha256"], 600, "st2play")
        for row in chart
    ]
    drivers = {"st22": "st2play", "st224": "st224", "st23": "st23"}
    inputs += [
        (row["id"], args.fixtures / row["filename"], row["sha256"], 20, drivers[row["driver"]])
        for row in suite
    ]
    for ident, source, digest, seconds, driver in inputs:
        if sha256(source.read_bytes()).hexdigest() != digest:
            raise ValueError(f"{source} does not match its pinned SHA-256")
        for rate in (44100, 48000):
            for reference in (driver, "openmpt"):
                folder = args.output / reference
                folder.mkdir(parents=True, exist_ok=True)
                stem = folder / f"{ident}-{rate}"
                command = [getattr(args, reference).resolve(), str(rate), str(seconds)]
                if reference == "openmpt":
                    command += ["linear", "0"]
                yield command + [source, stem.with_suffix(".csv"), stem.with_suffix(".raw")], stem


def render(item):
    command, stem = item
    with stem.with_suffix(".log").open("wb") as log:
        subprocess.run(command, stdout=log, stderr=log, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("corpus", "fixtures", "st2play", "st224", "st23", "openmpt", "output"):
        parser.add_argument(f"--{name}", required=True, type=Path)
    args = parser.parse_args()
    runs = list(captures(args))
    with ThreadPoolExecutor(max_workers=4) as executor:
        list(executor.map(render, runs))
    print(f"{len(runs)} captures in {args.output}")


if __name__ == "__main__":
    main()
