// Package eac3 identifies standalone E-AC-3 streams.
package eac3

import "github.com/BeatGlow/audio/codec/dolby/header"

// Identifier is the registered E-AC-3 codec name.
const Identifier = "E-AC-3"

// MatchPrefix reports whether prefix is an E-AC-3 syncframe prefix.
func MatchPrefix(prefix []byte) bool { return header.MatchPrefix(prefix, true) }
