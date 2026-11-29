// Package dsd registers DSF, DSDIFF and WavPack DSD decoding with audio.
package dsd

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecDSD) }
