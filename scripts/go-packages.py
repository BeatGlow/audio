#!/usr/bin/env python3
"""Print the Go packages that a change can affect, one per line.

The change is, in order of preference: CHECK_BASE...HEAD when CHECK_BASE is
set, the pushed or given range when pre-commit sets PRE_COMMIT_FROM_REF and
PRE_COMMIT_TO_REF, the staged files when there are any, or everything.

--changed prints only the packages that contain changed files. The default
also prints every package that depends on them, including through tests.
Nothing is printed when the change touches no Go code or fixtures.
"""

import json
import os
import subprocess
import sys

# A change to one of these can affect any package.
EVERYTHING = (
    "go.mod",
    "go.sum",
    ".golangci.yaml",
    ".pre-commit-config.yaml",
    ".github/workflows/checks.yaml",
    "scripts/check-go.sh",
    "scripts/go-packages.py",
)


def run(*command):
    return subprocess.run(command, check=True, capture_output=True, text=True).stdout


def changed_files():
    """Return the changed paths, or None to select every package."""
    base = os.environ.get("CHECK_BASE")
    from_ref = os.environ.get("PRE_COMMIT_FROM_REF")
    to_ref = os.environ.get("PRE_COMMIT_TO_REF")
    if base:
        diff = (base + "...HEAD",)
    elif from_ref and to_ref:
        base = from_ref
        diff = (from_ref + "..." + to_ref,)
    else:
        diff = ("--cached",)
    files = run("git", "diff", "--name-only", "--no-renames", *diff).split("\n")
    files = [name for name in files if name]
    if not files and not base:
        return None
    return files


def packages():
    stream = run("go", "list", "-e", "-json=ImportPath,Dir,Deps,TestImports,XTestImports", "./...")
    decoder = json.JSONDecoder()
    index = 0
    while index < len(stream):
        package, index = decoder.raw_decode(stream, index)
        yield package
        while index < len(stream) and stream[index].isspace():
            index += 1


def main():
    files = changed_files()
    if files is None or any(name in EVERYTHING for name in files):
        print("./...")
        return

    found = list(packages())
    root = os.getcwd()
    by_dir = {os.path.relpath(p["Dir"], root): p["ImportPath"] for p in found}
    changed = set()
    for name in files:
        # Fixtures are shared between packages, so any of them selects all.
        if "testdata" in name.split("/")[:-1]:
            print("./...")
            return
        if not name.endswith((".go", ".s")):
            continue
        directory = os.path.dirname(name) or "."
        if directory not in by_dir:
            # A removed package can break any former importer.
            print("./...")
            return
        changed.add(by_dir[directory])

    selected = set(changed)
    if "--changed" not in sys.argv[1:]:
        deps = {p["ImportPath"]: set(p.get("Deps", [])) for p in found}
        for p in found:
            reach = set(deps[p["ImportPath"]])
            for imported in p.get("TestImports", []) + p.get("XTestImports", []):
                reach.add(imported)
                reach |= deps.get(imported, set())
            if reach & changed:
                selected.add(p["ImportPath"])
    for name in sorted(selected):
        print(name)


if __name__ == "__main__":
    main()
