// Package golden_test records the current behavior of the decoders, encoders
// and format registry so that API rewrites can prove nothing changed.
//
// The cases run in a plain go test ./... and read the fixtures where they
// are. Run the comparison for this package alone with:
//
//	CGO_ENABLED=0 go test ./internal/test/golden/...
//	CGO_ENABLED=0 go test -tags purego ./internal/test/golden/...
//
// Records live in testdata/golden. The base records hold the output of the
// reference variant, arm64 without extra build settings. A variant is named
// GOARCH, followed by -purego for that build tag or -avx on amd64 processors
// with AVX when assembly is enabled. It stores only the keys that differ from
// the base records, in testdata/golden/variants/NAME. A variant without
// records is compared with the base records, so any difference fails.
//
// Under -race every golden test reports itself as skipped. Run go test with
// -v to see the reason. The race detector makes the comparison far slower
// than the rest of the module and changes the rounding of the Opus results.
//
// Pass -update to rewrite records. Update the reference variant first, then
// every other variant. On macOS, Rosetta runs the amd64 variants, and
// ROSETTA_ADVERTISE_AVX=1 enables AVX.
//
//	export CGO_ENABLED=0
//	go test ./internal/test/golden/ -update
//	go test -tags purego ./internal/test/golden/ -update
//	GOARCH=amd64 go test ./internal/test/golden/ -update
//	GOARCH=amd64 go test -tags purego ./internal/test/golden/ -update
//	ROSETTA_ADVERTISE_AVX=1 GOARCH=amd64 go test ./internal/test/golden/ -update
//
// The root .gitignore is an allowlist, so testdata/.gitignore keeps the
// records tracked. Records for the CLI come from ba info, built with the
// purego tag when the test has it.
//
// A key is compared exactly unless its name ends in ".stats". Those keys hold
// per channel RMS, peak and mean of floating point PCM and are compared with
// an absolute tolerance of statsTolerance. They give a variant independent
// check next to the exact hashes, which may differ between variants.
//
// Only adapter_test.go imports the public decoding and encoding API. After an
// API change, rewrite that file to satisfy the interfaces in subject_test.go
// and leave the records alone.
package golden_test
