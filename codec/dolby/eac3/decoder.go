// Package eac3 identifies standalone E-AC-3 streams and opens their decoder.
package eac3

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/bitstream"
)

// Identifier is the registered E-AC-3 codec name.
const Identifier = "E-AC-3"

// MatchPrefix reports whether prefix is an E-AC-3 syncframe prefix.
func MatchPrefix(prefix []byte) bool { return bitstream.MatchPrefix(prefix, true) }

// OpenDecoder opens a standalone E-AC-3 stream.
func OpenDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return bitstream.OpenDecoder(ctx, input, cfg, Identifier, true)
}
