# Go module releases

Forgejo is the source of record. Public Go tooling resolves
`github.com/BeatGlow/audio` through the GitHub repository, so publish each
release tag on both hosts at the same commit. Set `scratch` to a writable
absolute path for the release checks and their temporary files.

## Prepare the release PR

- Agree on the tracker profiles and limits to include after the active
  tracker PRs land. Update the [compatibility guide](compatibility.md) to
  match the verified profiles. Review the licenses and fixture notices for
  the files included in the release.
- Review the exported API before freezing it, including interfaces such as
  `audio.Source` and `audio.Sink`, the legacy `codec.Open` callback API,
  and replay diagnostics such as `mod.Replay.ChannelStates`. Use the
  candidate in a downstream project that exercises real decoding or
  playback. Record intentional v0.1.0 changes in the upgrade guide.
- Open a Forgejo PR from `dev` to `main`. Require a review and the
  **Go and repository checks**, **Go race tests** and **Go vulnerability
  scan** jobs on the release PR and future changes to `main`. Limit writes to
  `main` and creation of `v1.*` tags to the release workflow or release
  maintainers. Configure equivalent protections for the public copy.
- Prepare release notes with the Go version, supported targets and formats,
  and migration notes. Use the compatibility guide for details.

## Check the candidate

Use Go 1.27.4 for the first release verification. CI checks the normal and
scalar builds with CGO disabled, runs the Linux race detector with CGO
enabled, and scans for reachable Go vulnerabilities. Repeat the race
suite on macOS ARM64 with `CGO_ENABLED=0 go test -mod=readonly -race -count=1 ./...`.

On each supported backend, run the existing playback demo on a machine
with a default output device. Check that all three notes play, the first
two move between channels, and the process returns after the sound ends.
The demo opens the device, negotiates the format, runs the mixer, drains
the output and closes it.

```sh
CGO_ENABLED=0 go run ./internal/test/synth/scheduled-sine
```

Record the platform, output device and candidate commit with the results.

## Compare the public API

Use the same Go toolchain and build settings for both revisions. Run the
following once from each checkout's module root, with different output paths
inside the release scratch directory. Repeat for the platform-specific APIs
on Linux and macOS.

```sh
go install golang.org/x/exp/cmd/apidiff@v0.0.0-20261128033645-f63ec7c7eed0
CGO_ENABLED=0 GOWORK=off apidiff -m -w "$scratch/baseline.api" github.com/BeatGlow/audio
# In the candidate checkout:
CGO_ENABLED=0 GOWORK=off apidiff -m -w "$scratch/candidate.api" github.com/BeatGlow/audio
apidiff -m -incompatible "$scratch/baseline.api" "$scratch/candidate.api"
```

For v1.0.0, use v0.1.0 as the baseline and account for the intentional
changes. For later releases, compare against the latest stable v1 tag.
Review behavior changes alongside the type report, including cancellation,
seek results, memory ownership and the documented platform support.

## Publish and verify the tag

1. Merge the reviewed release PR. Record the resulting `main` commit SHA
   and verify the checks on that commit.
2. Publish that commit to GitHub's `main` using the configured mirror or a
   fast-forward push from an authorized release account. Confirm Forgejo
   and GitHub report the same `main` SHA before creating the candidate tag.
3. Create one annotated tag for the verified commit, starting with
   `v1.0.0-rc.1`. Push that tag to Forgejo and GitHub. Compare the peeled
   `refs/tags/<version>^{}` on both hosts with the recorded SHA.
4. Follow the public module check below. If the candidate needs a change,
   review the fix through `dev` and `main`, then tag a new RC.
5. When the RC passes, tag its exact commit `v1.0.0`, publish it on both
   hosts and repeat the public module check. Publish the release notes on
   Forgejo and link to them where users discover the module. Leave
   published tags in place and use a new version for a correction.

### Public module check

Run from an empty consumer directory outside the checkout. Set
`GOMODCACHE` to a fresh directory in the release scratch area. Use the
actual published tag in `version`.

```sh
export GOENV=off GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0
export GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org
export GOPRIVATE= GONOPROXY= GONOSUMDB= GOFLAGS=
version=v1.0.0-rc.1
export GOMODCACHE="$scratch/$version-modules"

go mod init example.com/beatglow-release-check
go get "github.com/BeatGlow/audio/pcm@$version"
go list -m github.com/BeatGlow/audio
go test -mod=readonly -count=1 -v -run '^ExampleSourceFromDecoder$' github.com/BeatGlow/audio/pcm
```

Check that `go list` reports the requested version and the example reports a
pass. The example decodes AAC through the public API and mixes the result
into a raw PCM sink. Run the downstream project against the same tag with
its local replacements and workspace overrides disabled.
