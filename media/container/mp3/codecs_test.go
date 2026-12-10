package mp3_test

import "github.com/BeatGlow/audio/media/codec/mp3"

func newCBR(kbps int) mp3.Codec { return mp3.Codec{BitrateKbps: kbps} }
