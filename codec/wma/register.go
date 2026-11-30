// Package wma registers ASF files containing Windows Media Audio 1 or 2.
package wma

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecWMA) }
