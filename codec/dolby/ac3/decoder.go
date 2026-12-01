// Package ac3 identifies standalone AC-3 streams and opens their decoder.
package ac3

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/bitstream"
)

// Identifier is the registered AC-3 codec name.
const Identifier = "AC-3"

// MatchPrefix reports whether prefix is an AC-3 syncframe prefix.
func MatchPrefix(prefix []byte) bool { return bitstream.MatchPrefix(prefix, false) }

// OpenDecoder opens a standalone AC-3 stream.
func OpenDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return bitstream.OpenDecoder(ctx, input, cfg, Identifier, false)
}
