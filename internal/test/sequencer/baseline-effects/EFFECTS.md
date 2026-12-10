# Supported replay profiles and effects

The baseline applies to four-channel, 31-sample M.K. ProTracker 2 with the
PAL CIA clock, XM 1.04 PCM with sample keymaps and a tick volume envelope,
S3M PCM, and IT PCM sample mode. Playback uses the typed instrument bank and
`sequencer.NewReplayPlayer`. See the [loader and replay API](../module-replay/README.md#loader-and-replay-api).

| Operation | MOD | XM | S3M PCM | IT sample mode | Verification |
| --- | --- | --- | --- | --- | --- |
| Set volume | `Cxx` | `Cxx`, volume column `10..50` | Volume column `0..64` | Volume column `0..64` | Tiny FM Tune order 0 row 45, plus a direct volume check in each focused replay. |
| Speed and tempo | `F01..1F`, `F20..FF` | `F01..1F`, `F20..FF` | `Axx`, `T20..FF` | `Axx`, `T20..FF` | Tiny FM Tune, Ohne Titel and Jingle Bells open with explicit speeds. The focused replays change speed and tempo and check the destination frames at the end of the affected rows. |
| Order jump and pattern break | `Bxx`, `Dxx` decimal row | `Bxx`, `Dxx` decimal row | `Bxx`, `Cxx` decimal row | `Bxx`, `Cxx` hexadecimal row | Jingle Bells order 0 row 15 and the focused jump into order 2 row 2. S3M and IT fixtures include a skipped native order. |
| Sample offset | `9xx` | `9xx` | `Oxx` | `Oxx` | Tiny FM Tune order 0 row 22 starts at source frame 512, matching the independent trace. Focused replays cover zero-parameter memory and ProTracker's second pointer update and short first pass. |
| Regular pitch slide up and down | `1xx`, `2xx` | `1xx`, `2xx` | `Fxx`, `Exx` | `Fxx`, `Exx` | robotsound order 1 row 63, Ohne Titel order 1 rows 60 and 62, and Jingle Bells order 2 row 60. Tests compare native pitch updates to independent traces and validate both directions and zero parameters. |
| Tone portamento | `3xx` | `3xx`, volume column `Fx` | `Gxx` | `Gxx`, volume column `193..202` | Focused replays set a target and continue with zero parameters. The same voice receives each pitch change. |
| Regular volume slide | `Axx` | `Axx`, regular volume-column slides | `Dxx` | `Dxx`, regular volume-column slides | robotsound order 1 row 11 and Ohne Titel order 0 row 8. Focused replays check gain and memory on later ticks. S3M also applies the first tick when the song requests fast volume slides. |
| Key-off or cut events | Sample replacement | Note `97` releases the XM envelope | Note `254` cuts PCM | Note `255` releases the sustain loop, note `254` cuts PCM | The focused replays check emitted controls. The [module-replay test](../module-replay/README.md#coverage-checklist) also checks the XM tail and the IT ending in rendered PCM. |

The replay reports an unsupported command with its zero-based native pattern,
row and channel. The parsed cells retain the command and parameter. The
baseline gate covers the effects in this table. The format-specific suites
cover additional effects such as fine slides, combined commands, delays
and cuts. [Baseline reference gates](reference/README.md),
[XM verification](../xm-verification/README.md) and
[IT verification](../it-verification/README.md).
