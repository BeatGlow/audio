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
- For decoder changes, update the `media/container/all`, `media/codec/all` or
  `media/sequencer/all` registration bundle when needed. Check the affected input through `ba info`,
  `ba transcode`, and `ba play` as applicable. Update CLI behavior and help
  for changes to supported inputs, codec reporting, or metadata.
- Run `go test ./cmd/ba` and verify the affected CLI path with a representative
  file. Confirm the selected output format for encoder changes and the
  reported codec and decoded audio for decoder changes.

### README format table

- Keep the `Format support` tables (Containers, Codecs and Sequencers) in
  `README.md` up to date. Update names, extensions, codec lists and the
  `Read`, `Write`, `Encode`, `Decode` and `Playback` status where the change
  affects them. Update CLI examples that cover the affected behavior.
- Check each status against the code and tests. Mark full support only when
  the reader or writer handles nearly every file of the format and its common
  profiles; otherwise mark it partial.
- Order container and codec rows by how commonly the format is used for audio
  in the wild, ignoring video. The tiers below list every row in table order.
  To add a format, check the tier descriptions from 1 to 5, pick the first
  one that describes it, and append it to the end of that tier's list. Its
  table row goes directly after the row of the format before it in the list.
  1. Mainstream, the formats of music downloads, streaming, phones and
     desktop audio. Containers: MP3, MP4, WAVE, FLAC, Ogg, ADTS. Codecs: MP3,
     AAC-LC, PCM, FLAC, Opus, HE-AAC, Vorbis.
  2. Platform and legacy consumer formats. Containers: AIFF, ASF, Audio CD,
     WebM, Matroska, MPEG-TS. Codecs: ALAC, G.711, WMA.
  3. Enthusiast lossless and high resolution. Containers: Monkey's Audio,
     WavPack, CAF, DSF, DSDIFF. Codecs: Monkey's Audio, WavPack, DSD.
  4. Surround, disc and legacy formats rarely met as standalone audio files.
     Containers: AC-3, DTS, SACD, Dolby TrueHD, LOAS. Codecs: AC-3, E-AC-3,
     DTS, IMA4, DST, Dolby TrueHD.
  5. Rare. Containers: TTA. Codecs: TTA.
- Order sequencer rows by the same method, with these tiers:
  1. The big four. Sequencers: MOD, XM, IT, S3M.
  2. Amiga and chip-music trackers, such as MED, OKT, AHX and HVL.
     Sequencers: none yet.
  3. Modern, such as MPTM and MO3. Sequencers: none yet.
  4. Legacy PC, such as 669, MTM, ULT, FAR and STM. Sequencers: STM, MTM.
  5. Scores and chip music that are not tracker modules. Sequencers: MIDI,
     SID.
- Update the lists above in the same change as the table.
- In the references column, use short standard identifiers or profile names
  for the parts implemented, such as `RFC 9639` or `ISO/IEC 14496-12`, each
  linked to its specification. Omit the reference for formats without a
  standard or profile.
- Record third-party code, tables and fixtures in `THIRD-PARTY.md`, one entry
  per component in the form "**component**: derived from *project* (license),
  upstream URL, commit." with the copyright notices.
- Record the results of both gates in the pull request or handoff. If either
  surface already describes the new behavior, record what you verified.
