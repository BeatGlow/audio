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
