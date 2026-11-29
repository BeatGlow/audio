// Package dsd registers DSF and uncompressed DSDIFF decoding with audio.
package dsd

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecDSD) }
