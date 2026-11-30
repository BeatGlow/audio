# MP3 decoder fork

The decoder in `internal/mp3` comes from go-mp3 v0.4.0 at
`ee5b0e67ede1524dde9e39c1b65c13df858e61d3`. It carries the upstream MIT
license. Go-mp3's decoder is a port of minimp3 at
`ea99364f61c14656440e8d77e9c233ccf3124633`, released under CC0-1.0.
[Go-mp3 source and provenance](https://github.com/tphakala/go-mp3/tree/ee5b0e67ede1524dde9e39c1b65c13df858e61d3),
[Minimp3 source and dedication](https://github.com/lieff/minimp3/tree/ea99364f61c14656440e8d77e9c233ccf3124633), and
[MIT license](LICENSE.md)

The BeatGlow stream reader borrows compressed data from a bounded buffer
and delivers normalized 32-bit samples in channel slices. It applies
encoder delay and padding from Xing/Info metadata before delivering samples.

## Stream recovery for the native replacement

After a valid leading ID3v2 tag, probing and decoding may skip a bounded
prefix while looking for consecutive, compatible Layer III frame headers.
The bytes before the first accepted frame occupy no audio time. Keep the
tag and any artwork available to callers.

Once audio framing is established, report a corrupt frame or a missing
bit-reservoir dependency as a decoding error after delivering the valid
PCM prefix. A damaged payload can affect later frames that borrow its
bytes. Resuming after a gap also requires rebuilding the transform overlap
and synthesis filter history. Silently omitting frames would shorten the
timeline and make Xing/Info gapless sample counts unreliable. A future
concealment mode would need to preserve sample positions and tell the
caller where it substituted audio.
