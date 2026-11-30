#!/usr/bin/env python3
"""Extract named Layer III fixtures without downloading the full ISO WAV ZIP."""

import argparse
import io
import re
import urllib.request
import zipfile
from pathlib import Path

BASE = "https://standards.iso.org/iso-iec/14496/-26/ed-2/en/"
BENCHMARK_CASES = (
    "l3_10101", "l3_10102", "l3_10103", "l3_10105",
    "l3_10202", "l3_20245", "l3_25208",
)
MAX_DOWNLOAD = 32 << 20


class RemoteZip(io.RawIOBase):
    def __init__(self, url):
        self.url = url
        self.offset = 0
        self.cache_start = 0
        self.cache = b""
        _, self.size = self.request(0, 0)

    def request(self, start, stop):
        if stop - start + 1 > MAX_DOWNLOAD:
            raise OSError("ISO byte range exceeds the download limit")
        # Distinguish ranges in intermediate HTTP caches.
        request = urllib.request.Request(
            f"{self.url}?range={start}-{stop}",
            headers={"Range": f"bytes={start}-{stop}", "Accept-Encoding": "identity"},
        )
        with urllib.request.urlopen(request, timeout=30) as response:
            reply = re.fullmatch(r"bytes (\d+)-(\d+)/(\d+)", response.headers.get("Content-Range", ""))
            if response.status != 206 or not reply or tuple(map(int, reply.groups()[:2])) != (start, stop):
                raise OSError(f"ISO server did not return bytes {start}-{stop}")
            data = response.read()
            if len(data) != stop - start + 1:
                raise OSError("short HTTP range")
            return data, int(reply.group(3))

    def seekable(self):
        return True

    def tell(self):
        return self.offset

    def seek(self, offset, whence=io.SEEK_SET):
        base = {io.SEEK_SET: 0, io.SEEK_CUR: self.offset, io.SEEK_END: self.size}[whence]
        if base + offset < 0:
            raise OSError("negative ZIP offset")
        self.offset = base + offset
        return self.offset

    def read(self, length=-1):
        end = self.size if length < 0 else min(self.size, self.offset + length)
        if end <= self.offset:
            return b""
        if not self.cache_start <= self.offset <= end <= self.cache_start + len(self.cache):
            self.cache_start = self.offset
            self.cache, _ = self.request(self.offset, min(self.size, max(end, self.offset + 4096)) - 1)
        start = self.offset - self.cache_start
        self.offset = end
        return self.cache[start : end - self.cache_start]


def copy_fixtures(archive, destination, names):
    entries = {Path(entry.filename).name: entry for entry in archive.infolist()}
    for name in names:
        if name not in entries:
            raise SystemExit(f"{name} is missing from the ISO archive")
        (destination / name).write_bytes(archive.read(entries[name]))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path)
    parser.add_argument("cases", nargs="*", default=BENCHMARK_CASES)
    parser.add_argument("--compressed-zip", type=Path)
    parser.add_argument("--mpg-only", action="store_true")
    args = parser.parse_args()
    if any(not re.fullmatch(r"l3_\d{5}", case) for case in args.cases):
        parser.error("expected Layer III case identifiers such as l3_10102")
    args.destination.mkdir(parents=True, exist_ok=True)
    if args.compressed_zip is None:
        with urllib.request.urlopen(BASE + "compressedMpeg12.zip", timeout=30) as stream:
            data = stream.read(MAX_DOWNLOAD + 1)
            if len(data) > MAX_DOWNLOAD:
                raise OSError("ISO compressed archive exceeds the download limit")
            source = io.BytesIO(data)
    else:
        source = args.compressed_zip
    with zipfile.ZipFile(source) as archive:
        copy_fixtures(archive, args.destination, [case + ".mpg" for case in args.cases])
    if not args.mpg_only:
        with zipfile.ZipFile(RemoteZip(BASE + "referencesWav.zip")) as archive:
            copy_fixtures(archive, args.destination, [case + ".wav" for case in args.cases])


if __name__ == "__main__":
    main()
