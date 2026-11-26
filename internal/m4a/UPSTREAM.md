# go-m4a source

BeatGlow's AAC demuxer uses the progressive and fragmented readers from
[go-m4a v0.8.0](https://github.com/tphakala/go-m4a/tree/2e7f236ef368cb9ac53c49f507cd17141c3aa3b6).
It reads MPEG-4 Audio sample tables and edit lists and reuses a bounded
read-ahead buffer for access units.

See [LICENSE.md](LICENSE.md) for the upstream license and BeatGlow attribution.
