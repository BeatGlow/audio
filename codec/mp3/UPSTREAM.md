# MP3 stream profile

BeatGlow decodes MPEG-1, MPEG-2, and MPEG-2.5 Layer III in pure Go. It
accepts mono and stereo at the native sample rate and keeps the PCM format
fixed for the stream. Free-format detection requires three compatible
headers at a consistent frame spacing.

The stream reader preserves leading ID3v2 metadata and artwork. It reads
Xing, Info, and VBRI frame counts and trims encoder delay and end padding
when present in the Xing or Info extension. Decoding uses a bounded
compressed input buffer on both files and forward-only streams.

The encoder writes MPEG-1 Layer III CBR from normalized PCM at 44.1 or
48 kHz. It uses long blocks and writes an Info frame with the delay, padding,
and frame count. The analysis and synthesis filters follow ISO/IEC 11172-3.
FFmpeg and mpg123 serve as independent reference decoders.

## Stream recovery

After a valid leading ID3v2 tag, probing and decoding may skip a bounded
prefix while looking for consecutive, compatible Layer III frame headers.
The bytes before the first accepted frame occupy no audio time.

Once audio framing is established, decoding returns the valid PCM prefix
and then reports a corrupt frame or missing bit-reservoir dependency with
`mp3.ErrCorruptStream`. Known metadata and padding can appear between
frames. Silently omitting damaged frames would shorten the timeline and
make gapless sample counts unreliable.

## Former decoder

The former decoder in `internal/mp3` came from go-mp3 v0.4.0 at
`ee5b0e67ede1524dde9e39c1b65c13df858e61d3`. It carries the upstream MIT
license. Go-mp3's decoder is a port of minimp3 at
`ea99364f61c14656440e8d77e9c233ccf3124633`, released under CC0-1.0.
[Go-mp3 source and provenance](https://github.com/tphakala/go-mp3/tree/ee5b0e67ede1524dde9e39c1b65c13df858e61d3),
[Minimp3 source and dedication](https://github.com/lieff/minimp3/tree/ea99364f61c14656440e8d77e9c233ccf3124633), and
[MIT license](LICENSE.md).
