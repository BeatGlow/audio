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

## Codec support

Do not use `purego` library loaders for codec support.
