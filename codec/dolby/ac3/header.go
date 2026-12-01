// Package ac3 identifies standalone AC-3 streams.
package ac3

import "github.com/BeatGlow/audio/codec/dolby/header"

// Identifier is the registered AC-3 codec name.
const Identifier = "AC-3"

// MatchPrefix reports whether prefix is an AC-3 syncframe prefix.
func MatchPrefix(prefix []byte) bool { return header.MatchPrefix(prefix, false) }
