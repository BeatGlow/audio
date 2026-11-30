// Package wma registers ASF files containing Windows Media Audio.
package wma

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecWMA) }
