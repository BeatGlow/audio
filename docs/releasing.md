# Go module releases

Forgejo at `git.maze.io/beatglow/audio` is the source of record. Public Go
tooling resolves `github.com/BeatGlow/audio` through the GitHub repository,
so publish each release tag on both hosts at the same commit. Set `scratch`
to a writable absolute path for the release checks and their temporary
files, and set `version` to the tag you are preparing, such as `v1.1.0`.

## Prepare the release

- Merge release changes into `main` through reviewed Forgejo pull requests.
  Require the **Go and repository checks**, **Go race tests** and **Go
  vulnerability scan** jobs. Limit writes to `main` and creation of `v1.*`
  tags to the release workflow or release maintainers. Configure equivalent
  protections for the public copy.
- Check the [tracker profiles](../media/README.md#tracker-modules) and
  limits against the release candidate. Check that
  [THIRD-PARTY.md](../THIRD-PARTY.md) lists every third-party component,
  table and fixture in the release, and that the license files it links to
  are present.
- Review the public API and the [upgrade guide](compatibility.md#updating-from-earlier-apis).
  Check single-file and multichannel playback, raw PCM tails, exact seeking
  through adapters, and cancellation while probing input.
- Check the package comments and the container, codec and sequencer tables
  under `Format support` in the README against the code.
- Prepare release notes with the Go version, supported targets and formats,
  and migration notes. Use the [compatibility guide](compatibility.md) for
  details.

## Check the candidate

Use the Go version pinned as `GO_VERSION` in
[the checks workflow](../.github/workflows/checks.yaml), Go 1.27.5 for v1.1.0. CI runs the
pre-commit checks and the scalar (`purego` tag) tests with CGO disabled,
vets the other supported targets, runs the arm64 tests under QEMU, runs the
Linux race detector with CGO enabled on the packages that use goroutines or
`sync`, and scans for reachable Go vulnerabilities. Pull requests check only
the files and packages they affect, and run the arm64 tests only when they
change arm64 code. Pushes to `main` check everything, so verify the release
commit's push run. Repeat the full race suite on macOS ARM64:

```sh
CGO_ENABLED=0 go test -mod=readonly -race -count=1 ./...
```

On each supported playback backend, run the playback demo on a machine with
a default output device. Check that all three notes play, the first two move
between channels, and the process returns after the sound ends. The demo
opens the device, negotiates the format, runs the mixer, drains the output
and closes it.

```sh
CGO_ENABLED=0 go run ./internal/test/synth/scheduled-sine
```

Record the platform, output device and candidate commit with the results.

## Review the public API

Use the same Go toolchain and build settings for every step. Run the block
as a script, since `set -eu` ends the shell on the first failure.

For a release that keeps the previous API, compare it against the latest
stable `v1` tag. Export the baseline into a new directory, then write one
API file from each module root.

```sh
set -eu
go install golang.org/x/exp/cmd/apidiff@v0.0.0-20261128033645-f63ec7c7eed0
baseline=$(git describe --tags --abbrev=0 --match 'v1.*' --exclude '*-*')
base=$(mktemp -d "$scratch/baseline.XXXXXX")
git archive "$baseline" | tar -x -C "$base"

for os in linux darwin; do
  (cd "$base" && GOOS=$os CGO_ENABLED=0 GOWORK=off \
    apidiff -m -w "$scratch/baseline-$os.api" github.com/BeatGlow/audio)
  GOOS=$os CGO_ENABLED=0 GOWORK=off \
    apidiff -m -w "$scratch/candidate-$os.api" github.com/BeatGlow/audio
  apidiff -m "$scratch/baseline-$os.api" "$scratch/candidate-$os.api"
done
```

The [compatibility policy](compatibility.md#compatibility-policy) allows
breaking changes. Describe each incompatible change in the release notes,
and review the new exported packages and symbols in the compatible changes.

A release that replaces the API, such as v1.1.0 with the `media` package,
gets a review of the final API instead, because the comparison lists every
symbol as removed or added. Print the exported API of each public package
and read it package by package:

```sh
set -eu
for pkg in $(CGO_ENABLED=0 go list ./... | grep -v /internal/); do
  echo "== $pkg"
  CGO_ENABLED=0 go doc -short "$pkg"
done > "$scratch/api.txt"
CGO_ENABLED=0 go test -count=1 ./internal/test/surface
```

The surface test checks that no exported signature names an internal type.
Check names, package placement and documentation, and that every removed
API has a row in the [upgrade guide](compatibility.md#from-v102-to-v110).

For either kind of release, review behavior changes alongside the API,
including cancellation, seek results, memory ownership and the documented
platform support.

## Publish and verify the tag

1. Record the `main` commit SHA to release and verify the checks on that
   commit.
2. Publish that commit to GitHub's `main` using the configured mirror or a
   fast-forward push from an authorized release account. Confirm Forgejo and
   GitHub report the same `main` SHA before creating the tag.
3. For a minor release, create an annotated release candidate tag first, such
   as `v1.1.0-rc.1`. A patch release can use its final tag directly. Push the
   tag to Forgejo and GitHub, and compare the peeled
   `refs/tags/<version>^{}` on both hosts with the recorded SHA.
4. Follow the public module check below. If a candidate needs a change,
   review the fix into `main`, then tag a new candidate.
5. When a candidate passes, tag its exact commit with the final version,
   publish it on both hosts and repeat the public module check.
6. For every release, publish the release notes on Forgejo and link to them
   where users discover the module. Leave published tags in place and use a
   new version for a correction.

### Public module check

Run from an empty consumer directory outside the checkout. Set `GOMODCACHE`
to a fresh directory in the release scratch area. Set `version` to the
published tag you are checking.

```sh
export GOENV=off GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0
export GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org
export GOPRIVATE= GONOPROXY= GONOSUMDB= GOFLAGS=
export GOMODCACHE="$scratch/$version-modules"

go mod init example.com/beatglow-release-check
go get -t "github.com/BeatGlow/audio/media@$version" "github.com/BeatGlow/audio/waveform@$version"
go list -m github.com/BeatGlow/audio
go test -mod=readonly -count=1 -v -run '^Example(NewReader|File)$' \
  github.com/BeatGlow/audio/media github.com/BeatGlow/audio/waveform
```

Check that `go list` reports the requested version and both examples pass.
Build BeatGlow Player against that tag with its local replacements and
workspace overrides disabled. Exercise real remote fixtures, a multichannel
waveform and cancellation during a read.
