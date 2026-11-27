#!/bin/sh
set -eu

# The race runtime in Go 1.27 supports CGO-free builds on Darwin ARM64.
case "$(go env GOOS)/$(go env GOARCH)" in
    darwin/arm64)
        exec go test -mod=readonly -race -count=1 ./...
        ;;
    *)
        printf '%s\n' 'Go 1.27 race instrumentation requires CGO on this target; running the suite at multiple GOMAXPROCS settings with CGO disabled.'
        exec go test -mod=readonly -count=1 -cpu=1,4 ./...
        ;;
esac
