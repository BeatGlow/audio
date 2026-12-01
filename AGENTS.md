# Writing for BeatGlow Audio

Use plain ASCII punctuation in English prose. Use straight quotes, ordinary
spaces, and hyphens. Write ranges and relationships with words when that reads
better. Avoid smart quotes, long dashes, decorative arrows, lookalike symbols,
and invisible characters.

Keep intentional Unicode in names, quotations, specification notation,
licensing text, and data. This includes test fixtures and strings that need
to handle Unicode as part of the program.

Before delivering user-facing prose, apply the `humanizer:humanizer` skill.
Use it for replies, documentation, release notes, and pull request text.
Preserve technical claims, names, and attribution when editing.

## Package boundaries

Get explicit user authorization before adding an internal package. First
check whether an existing public API can serve the caller or whether a
shared primitive belongs in a public package. For an import cycle, explain
the viable dependency directions and their public API tradeoffs before
asking for approval.

## Test fixtures

Commit fixtures of 1 MB or less as regular Git files. Put a larger fixture
under a `testdata/heavy/` directory that has its own `go.mod`, where Git LFS
tracks the extensions listed in `.gitattributes`. Add a new extension there
and to `.gitignore`. The nested module keeps the directory out of the
published module, so tests that read it must skip when a file is missing or is
still an LFS pointer. Release check examples use only regular files.

## Codec support

Do not use `purego` library loaders for codec support.

### Greenfield implementations

Implement new encoders and decoders from scratch. Use standards body
publications, shared specifications, research studies, or textbooks as
implementation references.

Lookup tables may be copied from third-party projects without attribution
when the specification defines the table values.

### Validation and optimization

1. Implement the codec and validate it against authoritative or representative
   text fixtures with known expected results before starting optimization.
2. Use Go profiling to identify hot paths in the pure Go baseline. Run Go
   benchmarks before and after each pure Go or vectorized assembly
   optimization to substantiate performance claims.
3. Use the same fixtures to validate each optimized path and compare benchmark
   results on the same workloads. When adding assembly, verify the pure Go
   fallback as well. Record the benchmark commands and results with the change.

## Encoder and decoder change gates

Apply both gates whenever you add, remove, or update an encoder or decoder,
including changes to shared code that affect its behavior. Include any needed
CLI and README updates in the same change.

### BeatGlow Audio CLI

- For encoder changes, review `cmd/ba/transcode_formats.go` and the
  `ba transcode` help. Update targets, aliases, extension inference, and PCM
  conversion when support, options, defaults, or input constraints change.
  Resolve shared extensions with a documented default or an explicit
  `--format`.
- For decoder changes, update the `codec/all` or `tracker/all` registration
  bundle when needed. Check the affected input through `ba info`,
  `ba transcode`, and `ba play` as applicable. Update CLI behavior and help
  for changes to supported inputs, codec reporting, or metadata.
- Run `go test ./cmd/ba` and verify the affected CLI path with a representative
  file. Confirm the selected output format for encoder changes and the
  reported codec and decoded audio for decoder changes.

### README format table

- Check the affected rows in the `Codec support` table in `README.md`. Update
  the format and container names, `Encode` and `Decode` status, attribution,
  and linked footnotes where the change affects them. Update CLI examples
  that cover the affected behavior.
- When editing the table, check the affected Green field implementations
  against the code and its format references. Use short standard identifiers
  or profile names for the parts implemented. Link to the reference when
  available and omit the reference for formats without a standard or profile.
- Record the results of both gates in the pull request or handoff. If either
  surface already describes the new behavior, record what you verified.
