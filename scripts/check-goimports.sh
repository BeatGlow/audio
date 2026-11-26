#!/bin/sh
set -eu

if [ "$#" -eq 0 ]; then
    set -- .
fi

unformatted=$(goimports -l -local github.com/BeatGlow/audio -- "$@")
if [ -n "$unformatted" ]; then
    printf 'Run goimports -w -local github.com/BeatGlow/audio on these files:\n%s\n' "$unformatted" >&2
    exit 1
fi
