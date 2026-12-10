#!/bin/sh
# Run one Go check on the packages that the current change can affect.
# See scripts/go-packages.py for how the change is found.
set -eu

# Run the expensive checks (full tests, race and lint) one at a time per
# repository, across worktrees, so parallel pushes queue instead of loading
# the machine together. Vet and the changed-package unit tests run unlocked.
# The probe only decides whether to print the waiting note; the check itself
# runs once, under the blocking lock, so its own exit status is kept.
case ${1:-} in
    test | race | lint) expensive=1 ;;
    *) expensive= ;;
esac
if [ -n "$expensive" ] && [ -z "${BEATGLOW_CHECK_LOCKED:-}" ] &&
    common=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null); then
    export BEATGLOW_CHECK_LOCKED=1
    lock=$common/check-go.lock
    if [ -x /usr/bin/lockf ]; then
        /usr/bin/lockf -s -t 0 "$lock" true ||
            echo "check-go: waiting for another check to finish" >&2
        exec /usr/bin/lockf -s "$lock" sh "$0" "$@"
    elif command -v flock >/dev/null 2>&1; then
        flock -n "$lock" true ||
            echo "check-go: waiting for another check to finish" >&2
        exec flock "$lock" sh "$0" "$@"
    else
        echo "check-go: no lockf or flock; running without the lock" >&2
    fi
fi

mode=$1
shift

case "$mode" in
    vet | lint | unit) selected=$(python3 scripts/go-packages.py --changed) ;;
    *) selected=$(python3 scripts/go-packages.py) ;;
esac

if [ -z "$selected" ]; then
    echo "No Go packages to check."
    exit 0
fi

# Import paths contain no spaces, so word splitting is safe.
# shellcheck disable=SC2086
set -- "$@" $selected

case "$mode" in
    vet) exec go vet -mod=readonly "$@" ;;
    test | unit) exec go test -mod=readonly -count=1 "$@" ;;
    lint)
        if [ "$selected" = "./..." ]; then
            exec golangci-lint run
        fi
        # golangci-lint takes directories, not import paths.
        # shellcheck disable=SC2046,SC2086
        exec golangci-lint run $(go list -f '{{.Dir}}' $selected)
        ;;
    race)
        # The race runtime in Go 1.27 supports CGO-free builds on Darwin ARM64.
        case "$(go env GOOS)/$(go env GOARCH)" in
            darwin/arm64)
                exec go test -mod=readonly -race -count=1 "$@"
                ;;
            *)
                printf '%s\n' 'Go 1.27 race instrumentation requires CGO on this target; testing at multiple GOMAXPROCS settings with CGO disabled.'
                exec go test -mod=readonly -count=1 -cpu=1,4 "$@"
                ;;
        esac
        ;;
    *)
        echo "unknown check: $mode" >&2
        exit 2
        ;;
esac
