//go:build race

package ogg_test

// The race build rounds floating-point decoding differently, so the digests
// of float PCM in the golden records do not apply.
const raceBuild = true
