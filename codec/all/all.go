// Package all registers all built-in file codecs with audio.
package all

import (
	_ "github.com/BeatGlow/audio/codec/aac"
	_ "github.com/BeatGlow/audio/codec/aiff"
	_ "github.com/BeatGlow/audio/codec/alac"
	_ "github.com/BeatGlow/audio/codec/ape"
	_ "github.com/BeatGlow/audio/codec/cdda"
	_ "github.com/BeatGlow/audio/codec/dolby"
	_ "github.com/BeatGlow/audio/codec/dsd"
	_ "github.com/BeatGlow/audio/codec/flac"
	_ "github.com/BeatGlow/audio/codec/matroska"
	_ "github.com/BeatGlow/audio/codec/mp3"
	_ "github.com/BeatGlow/audio/codec/opus"
	_ "github.com/BeatGlow/audio/codec/truehd"
	_ "github.com/BeatGlow/audio/codec/vorbis"
	_ "github.com/BeatGlow/audio/codec/wave"
	_ "github.com/BeatGlow/audio/codec/wma"
)
