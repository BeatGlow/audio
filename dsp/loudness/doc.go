// Package loudness measures integrated loudness and true peak from PCM
// and applies fixed gain to buffers or playback sources.
//
// For a playlist, normalize each track using its own measurement. To preserve
// an album's relative levels, use the loudest track's integrated loudness and
// the highest true peak across the album as a shared reference. Measure a
// continuous mix as a single source.
//
// Measurement uses the [ITU-R BS.1770-5] integrated loudness algorithm,
// position weights for labelled channels, and the Annex 2 true-peak
// interpolator. The LFE channel contributes to true peak. [AES77-2023]
// and the [AES loudness guidance] describe distribution and album normalization.
//
// # Reference checks
//
// Unpack the [ITU BS.2217 files], including the separately published 8-,
// 10-, 12-, and 24-channel archives, and the [EBU loudness test set] into
// their own directories. From the module root, run:
//
//	BEATGLOW_ITU_FIXTURES=/path/to/itu BEATGLOW_EBU_FIXTURES=/path/to/ebu \
//	  go test -v -run 'Test(ITU|EBU)ReferenceFiles$' ./dsp/loudness
//
// The tests cover integrated loudness and true peak. Immersive ITU fixtures
// use the published channel order when the WAVE header cannot describe all
// positions.
//
// [ITU-R BS.1770-5]: https://www.itu.int/rec/R-REC-BS.1770-5-202311-I
// [AES77-2023]: https://aes.org/publications/standards-store/?id=139
// [AES loudness guidance]: https://aes.org/resources/audio-topics/loudness-project/loudness-normalization/
// [ITU BS.2217 files]: https://www.itu.int/oth/R1102000001
// [EBU loudness test set]: https://tech.ebu.ch/publications/ebu_loudness_test_set
package loudness
